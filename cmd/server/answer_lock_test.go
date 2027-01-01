package main

import (
	"errors"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// The consumer has already counted wake 4. Can a locking reader certify it
// while the replacement transaction is between updating state and waking?
func TestAnswerLock(t *testing.T) {
	checkAnswerLock(t, "changes", true)
}

func TestAnswerReservation(t *testing.T) {
	t.Run("same", func(t *testing.T) { checkAnswerLock(t, "approve", true) })
	t.Run("rejected", func(t *testing.T) { checkAnswerLock(t, "changes", false) })
}

func checkAnswerLock(t *testing.T, replacement string, present bool) {
	l := newLab(t)
	id := l.queue
	openQuestion(t, l.ctx, l.server, id)
	call := func(name string, seq int) error {
		c := ir.Call{Activity: name, Token: name}
		if seq == 5 {
			c.Token = "replacement"
		}
		c.Input = ir.Value{Data: map[string]any{"seq": seq}}
		r, err := question.Execute(l.ctx, l.DB, id, c)
		if r.Superseded {
			return errors.New("unexpected supersession")
		}
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(call("FindAnswers", 0))
	must(call("SendQuestion", 1))
	for i, text := range []string{"approve", replacement} {
		ok, err := question.Submit(l.ctx, l.DB, id, question.Event{ID: []string{"first", "replacement"}[i], Kind: "answer", Version: 1, Base: i, Text: text, Author: "operator", Source: "local", Present: i == 0 || present})
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if i == 0 {
			must(call("AcceptAnswer", 3))
		}
	}

	// One historical approval through wake 4. Each policy gets an
	// independent local publication slot for the same locked observations.
	l.exec("CREATE TABLE permits(policy text PRIMARY KEY)")
	barrier, err := l.DB.BeginTx(l.ctx, nil)
	must(err)
	defer barrier.Rollback()
	_, err = barrier.ExecContext(l.ctx, "LOCK TABLE question_effects IN SHARE MODE")
	must(err)
	var pid int
	must(barrier.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
	reader, err := l.DB.BeginTx(l.ctx, nil)
	must(err)
	defer reader.Rollback()
	// Establish all three backends before the first pg_stat_activity
	// snapshot in the barrier transaction.
	must(l.DB.PingContext(l.ctx))
	writer := make(chan error, 1)
	go func() { writer <- call("AcceptAnswer", 5) }()
	waitForBlockedWriter(t, l.ctx, barrier, pid)
	var writerPID int
	must(barrier.QueryRowContext(l.ctx, "SELECT pid FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid))", pid).Scan(&writerPID))

	const view = `SELECT (state->>'pending')::boolean,(state->>'answerVersion')::int,
 (SELECT max(seq) FROM question_wakes WHERE run_id=$1),state->>'answer' FROM questions WHERE run_id=$1`
	type observed struct {
		pending       bool
		version, wake int
		answer        string
	}
	var before, joined, after observed
	must(l.DB.QueryRowContext(l.ctx, view, id).Scan(&before.pending, &before.version, &before.wake, &before.answer))
	done := make(chan error, 1)
	go func() {
		done <- reader.QueryRowContext(l.ctx, view+" FOR UPDATE", id).Scan(&joined.pending, &joined.version, &joined.wake, &joined.answer)
	}()
	waitForBlockedWriter(t, l.ctx, barrier, writerPID)
	must(barrier.Commit())
	must(<-writer)
	must(<-done)
	reserve := func(policy string, v observed, match bool) {
		t.Helper()
		if match && !v.pending && v.wake == 4 {
			_, err := reader.ExecContext(l.ctx, "INSERT INTO permits VALUES($1)", policy)
			must(err)
		}
	}
	reserve("joined", joined, true)
	reserve("text", joined, joined.answer == "approve")
	reserve("version", joined, joined.version == 1)
	must(reader.QueryRowContext(l.ctx, view, id).Scan(&after.pending, &after.version, &after.wake, &after.answer))
	reserve("split", after, true)
	must(reader.Commit())
	var slots string
	must(l.DB.QueryRowContext(l.ctx, "SELECT string_agg(policy,',' ORDER BY policy) FROM permits").Scan(&slots))
	t.Logf("reserved=%s", slots)
	t.Logf("before=%+v locking=%+v after=%+v", before, joined, after)
	want := "joined"
	locked := observed{false, 2, 4, replacement}
	latest := observed{false, 2, 6, replacement}
	if replacement == "approve" {
		want = "joined,text"
	}
	if !present {
		want = "joined,split,text,version"
		locked = observed{false, 1, 4, "approve"}
		latest = locked
	}
	if before != (observed{true, 1, 4, "approve"}) || joined != locked || after != latest || slots != want {
		t.Fatal("unexpected version pairing or reservation")
	}
}
