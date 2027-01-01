package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

type approvalCommand struct {
	ID, Invocation, Digest string
	Generation, Expires    int
}

type approvalWait struct {
	Invocation, Digest string
	Generation, Tick   int
	Applied            *approvalCommand
}

func (w *approvalWait) decide(c approvalCommand) string {
	if w.Applied != nil && c.ID == w.Applied.ID {
		if c != *w.Applied {
			return "conflict"
		}
		return "already applied"
	}
	if c.Invocation != w.Invocation || c.Generation != w.Generation || c.Digest != w.Digest {
		return "stale"
	}
	if c.Expires <= w.Tick {
		return "expired"
	}
	if w.Applied != nil {
		return "closed"
	}
	w.Applied = &c
	return "applied"
}

func updateWait(ctx workflow.Context, state approvalWait, block bool) (approvalWait, error) {
	if err := workflow.SetQueryHandler(ctx, "wait", func() (approvalWait, error) { return state, nil }); err != nil {
		return state, err
	}
	if err := workflow.SetUpdateHandler(ctx, "approve", func(ctx workflow.Context, c approvalCommand) (string, error) {
		if block {
			workflow.GetSignalChannel(ctx, "advance").Receive(ctx, &state.Digest)
			state.Generation++
			block = false
		}
		return state.decide(c), nil
	}); err != nil {
		return state, err
	}
	var action string
	workflow.GetSignalChannel(ctx, "control").Receive(ctx, &action)
	if err := workflow.Await(ctx, func() bool { return workflow.AllHandlersFinished(ctx) }); err != nil {
		return state, err
	}
	if action == "roll" {
		return state, workflow.NewContinueAsNewError(ctx, updateWait, state, false)
	}
	return state, nil
}

func TestApprovalUpdate(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(updateWait)
	state := approvalWait{Invocation: "publish", Digest: "A", Generation: 1, Tick: 10}
	cmd := approvalCommand{ID: "yes", Invocation: "publish", Digest: "B", Generation: 2, Expires: 11}
	run, err := s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: time.Minute}, updateWait, state, true)
	must(err)
	id := run.GetRunID()
	options := func(c approvalCommand, transport string) client.UpdateWorkflowOptions {
		return client.UpdateWorkflowOptions{WorkflowID: key, RunID: id, UpdateID: transport, UpdateName: "approve", Args: []any{c}, WaitForStage: client.WorkflowUpdateStageAccepted}
	}
	old := approvalCommand{"old", "publish", "A", 1, 11}
	offline, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	// The service can report cancellation before the local context expires.
	var timeout *client.WorkflowUpdateServiceTimeoutOrCanceledError
	if _, err := s.temporal.UpdateWorkflow(offline, options(old, old.ID)); !errors.As(err, &timeout) {
		t.Fatal("expected caller timeout before worker start", err)
	}
	must(w.Start())
	defer w.Stop()
	deliver := func(c approvalCommand, transport string) client.WorkflowUpdateHandle {
		h, err := s.temporal.UpdateWorkflow(ctx, options(c, transport))
		must(err)
		return h
	}
	send := func(c approvalCommand) client.WorkflowUpdateHandle { return deliver(c, c.ID) }
	bound := func(c approvalCommand) client.WorkflowUpdateHandle {
		raw, err := json.Marshal(c)
		must(err)
		return deliver(c, fmt.Sprintf("%s/%x", c.ID, sha256.Sum256(raw)))
	}
	query := func() approvalWait {
		v, err := s.temporal.QueryWorkflow(ctx, key, id, "wait")
		must(err)
		var got approvalWait
		must(v.Get(&got))
		return got
	}
	check := func(h client.WorkflowUpdateHandle, want string) {
		t.Helper()
		var got string
		must(h.Get(ctx, &got))
		if got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	signal := func(name, value string) { must(s.temporal.SignalWorkflow(ctx, key, id, name, value)) }
	// Lose the client handle after acceptance. Query before authorizing apply.
	send(old)
	if before := query(); before.Applied != nil || before.Digest != "A" {
		t.Fatal(before)
	}
	duplicate := send(old)
	signal("advance", "B")
	check(duplicate, "stale")
	if after := query(); after.Digest != "B" || after.Applied != nil {
		t.Fatal(after)
	}
	send(cmd)
	check(send(cmd), "applied")
	check(s.temporal.GetWorkflowUpdateHandle(client.GetWorkflowUpdateHandleOptions{WorkflowID: key, RunID: id, UpdateID: cmd.ID}), "applied")
	changed := cmd
	changed.Digest = "A"
	check(send(changed), "applied") // Same transport ID returns the previous result.
	if got := query(); got.Applied == nil || *got.Applied != cmd {
		t.Fatal(got)
	}
	check(bound(changed), "conflict")
	check(bound(cmd), "already applied")
	signal("control", "roll")
	for {
		desc, err := s.temporal.DescribeWorkflowExecution(ctx, key, "")
		must(err)
		if next := desc.WorkflowExecutionInfo.Execution.RunId; next != id {
			id = next
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	check(send(changed), "conflict")
	check(send(cmd), "conflict") // This run has now cached the conflict.
	check(bound(cmd), "already applied")
	check(bound(changed), "conflict")
	for _, probe := range []struct {
		c    approvalCommand
		want string
	}{
		{approvalCommand{"stale", "publish", "A", 1, 11}, "stale"},
		{approvalCommand{"expired", "publish", "B", 2, 10}, "expired"},
		{approvalCommand{"second", "publish", "B", 2, 11}, "closed"},
	} {
		check(send(probe.c), probe.want)
	}
	signal("control", "finish")
	var final approvalWait
	must(run.Get(ctx, &final))
	if final.Applied == nil || *final.Applied != cmd {
		t.Fatal(final)
	}
	t.Logf("same-run changed payload=applied, after rollover changed then original=conflict, stored=%+v", final.Applied)
}

// The wake carries only the inbox key. The transaction reads current
// evidence and stores the decision with its receipt.
func inboxWait(ctx workflow.Context) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 5 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 2}})
	ch := workflow.GetSignalChannel(ctx, "wake")
	var result string
	for {
		var id string
		ch.Receive(ctx, &id)
		switch id {
		case "finish":
			return result, nil
		case "roll":
			return "", workflow.NewContinueAsNewError(ctx, inboxWait)
		}
		if err := workflow.ExecuteActivity(ctx, "apply", id).Get(ctx, &result); err != nil {
			return "", err
		}
	}
}

func approvalInbox(t *testing.T, l *lab, state approvalWait) (func(approvalCommand) string, func(context.Context, string) (string, error)) {
	t.Helper()
	ctx := l.ctx
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	l.exec("CREATE TABLE waiting(state jsonb NOT NULL)")
	l.exec("CREATE TABLE inbox(id text PRIMARY KEY, payload jsonb NOT NULL, result text, deliveries int DEFAULT 0)")
	encode := func(v any) []byte { b, err := json.Marshal(v); must(err); return b }
	l.exec("INSERT INTO waiting VALUES ($1)", encode(state))
	submit := func(c approvalCommand) string {
		var result string
		err := l.DB.QueryRowContext(ctx, `INSERT INTO inbox(id,payload) VALUES($1,$2)
 ON CONFLICT(id) DO UPDATE SET id=excluded.id
 RETURNING CASE WHEN payload<>$2::jsonb THEN 'conflict' ELSE coalesce(result,'received') END`, c.ID, encode(c)).Scan(&result)
		must(err)
		return result
	}
	apply := func(ctx context.Context, id string) (string, error) {
		tx, err := l.DB.BeginTx(ctx, nil)
		if err != nil {
			return "", err
		}
		defer tx.Rollback()
		var raw, payload []byte
		var prior string
		if err = tx.QueryRowContext(ctx, "SELECT state FROM waiting FOR UPDATE").Scan(&raw); err != nil {
			return "", err
		}
		if err = tx.QueryRowContext(ctx, "SELECT payload,coalesce(result,'') FROM inbox WHERE id=$1 FOR UPDATE", id).Scan(&payload, &prior); err != nil {
			return "", err
		}
		if prior == "" {
			var current approvalWait
			var c approvalCommand
			if err = json.Unmarshal(raw, &current); err != nil {
				return "", err
			}
			if err = json.Unmarshal(payload, &c); err != nil {
				return "", err
			}
			prior = current.decide(c)
			data, err := json.Marshal(current)
			if err != nil {
				return "", err
			}
			if _, err = tx.ExecContext(ctx, "UPDATE waiting SET state=$1", data); err != nil {
				return "", err
			}
		}
		if _, err = tx.ExecContext(ctx, "UPDATE inbox SET result=$2,deliveries=deliveries+1 WHERE id=$1", id, prior); err != nil {
			return "", err
		}
		return prior, tx.Commit()
	}
	return submit, apply
}

func TestApprovalInbox(t *testing.T) {
	l := newLab(t)
	ctx := l.ctx
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	state := approvalWait{Invocation: "publish", Digest: "A", Generation: 1, Tick: 10}
	submit, apply := approvalInbox(t, l, state)
	run, err := l.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: l.queue, TaskQueue: l.queue, WorkflowExecutionTimeout: time.Minute}, inboxWait)
	must(err)
	wake := func(id string) { must(l.temporal.SignalWorkflow(ctx, l.queue, "", "wake", id)) }
	old := approvalCommand{"old", "publish", "A", 1, 11}
	if submit(old) != "received" {
		t.Fatal("offline submission failed")
	}
	wake(old.ID)
	state.Digest, state.Generation = "B", 2
	rawState, err := json.Marshal(state)
	must(err)
	l.exec("UPDATE waiting SET state=$1", rawState)
	cmd := approvalCommand{"yes", "publish", "B", 2, 11}
	changed := cmd
	changed.Digest = "A"
	if submit(cmd) != "received" || submit(cmd) != "received" || submit(changed) != "conflict" {
		t.Fatal("offline duplicate")
	}
	wake(cmd.ID)
	wake(cmd.ID)
	w := worker.New(l.temporal, l.queue, worker.Options{})
	w.RegisterWorkflow(inboxWait)
	w.RegisterActivityWithOptions(apply, activity.RegisterOptions{Name: "apply"})
	must(w.Start())
	defer w.Stop()
	wait := func(id string, n int) {
		for {
			var deliveries int
			must(l.DB.QueryRowContext(ctx, "SELECT deliveries FROM inbox WHERE id=$1", id).Scan(&deliveries))
			if deliveries == n {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	wait(cmd.ID, 2)
	if submit(old) != "stale" || submit(cmd) != "applied" || submit(changed) != "conflict" {
		t.Fatal("unexpected receipt")
	}
	wake("roll")
	for {
		desc, err := l.temporal.DescribeWorkflowExecution(ctx, l.queue, "")
		must(err)
		if desc.WorkflowExecutionInfo.Execution.RunId != run.GetRunID() {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	wake(cmd.ID)
	wait(cmd.ID, 3)
	wake("finish")
	var result string
	must(run.Get(ctx, &result))
	var raw []byte
	must(l.DB.QueryRowContext(ctx, "SELECT state FROM waiting").Scan(&raw))
	var got approvalWait
	must(json.Unmarshal(raw, &got))
	if result != "applied" || got.Applied == nil || *got.Applied != cmd || submit(changed) != "conflict" {
		t.Fatal(result, got)
	}
	t.Log("offline receipt=received old=stale current=applied changed=conflict wakes=3")
}
