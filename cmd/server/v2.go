package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"
)

func v2(raw []byte) bool {
	var header struct{ Version int }
	return json.Unmarshal(raw, &header) == nil && header.Version == 2
}
func (s *server) saveRaw(ctx context.Context, raw json.RawMessage) (string, error) {
	if !v2(raw) {
		var d engine.Definition
		if err := engine.Decode(raw, &d); err != nil {
			return "", err
		}
		return s.save(ctx, d)
	}
	raw, err := s.pin(ctx, raw)
	if err != nil {
		return "", err
	}
	p, err := ir.Compile(raw, review.Registry())
	if err != nil {
		return "", err
	}
	id, b, err := ir.Revision(raw)
	if err != nil {
		return "", err
	}
	var graph ir.Graph
	if err = ir.Decode(raw, &graph); err != nil {
		return "", err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	const save = "INSERT INTO revisions (id,name,definition) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING"
	for _, ref := range graph.References() {
		child := graph.Library[ref]
		var header struct{ Name string }
		if err = json.Unmarshal(child, &header); err != nil {
			return "", err
		}
		if _, err = tx.ExecContext(ctx, save, ref, header.Name, []byte(child)); err != nil {
			return "", err
		}
	}
	if _, err = tx.ExecContext(ctx, save, id, p.Name(), b); err != nil {
		return "", err
	}
	err = tx.Commit()
	return id, err
}

func (s *server) startV2(ctx context.Context, id, revision string, raw json.RawMessage, input ir.Value, provider string) error {
	p, err := ir.Compile(raw, review.Registry())
	if err != nil {
		return err
	}
	if provider == "factory-acp" && p.EntryActivity() != "ReadFactory" {
		return fmt.Errorf("expected factory entry")
	}
	if provider == "panel-acp" && p.EntryActivity() != "ReadPanel" {
		return fmt.Errorf("live panel requires ReadPanel entry")
	}
	if err = checkStart(p, input, id); err != nil {
		return err
	}
	b, err := json.Marshal(input)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT INTO runs(id,revision,input,start_pending) VALUES($1,$2,$3,true)", id, revision, b); err != nil {
		return err
	}
	if review.IsRead(p.EntryActivity()) {
		r, err := runtime.ReviewInput(ctx, input, provider)
		if err != nil {
			return err
		}
		if r.Factory != nil {
			r.Factory.References = p.FieldType("FactoryState", "patch") == "optional:artifact:string"
		}
		state, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO reviews(run_id,state) VALUES($1,$2)", id, state); err != nil {
			return err
		}
	}
	if p.EntryActivity() == "ReadQuestion" {
		q, err := question.New(input)
		if err != nil {
			return err
		}
		state, err := json.Marshal(q)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO questions(run_id,state) VALUES($1,$2)", id, state); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Return the committed ID even if the RPC reply is lost. A second
	// HTTP submission would create a different logical run.
	if err = s.dispatchStart(ctx, id); err != nil {
		log.Printf("pending start %s: %v", id, err)
	}
	return nil
}

// Serialize cancellation with BeginV2. A submitter may already have read
// the intent, so clearing start_pending alone cannot prevent execution.
func (s *server) cancelRun(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `UPDATE runs r SET start_pending=false, status='canceled',
 detail=CASE WHEN r.status='canceled' THEN r.detail ELSE 'Canceled before initial execution' END
 FROM revisions v WHERE r.id=$1 AND r.revision=v.id AND v.definition->>'version'='2'
 AND r.status IN ('starting','start_unknown','canceled')`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	err = s.temporal.CancelWorkflow(ctx, id, "")
	var missing *serviceerror.NotFound
	if n != 0 && errors.As(err, &missing) {
		return nil
	}
	return err
}

// Only the initial start uses this path. Never use SignalWithStart here,
// since that would allow a second execution after a fast completion.
func (s *server) dispatchStart(ctx context.Context, id string) error {
	var raw, input []byte
	err := s.DB.QueryRowContext(ctx, `SELECT v.definition,r.input FROM runs r JOIN revisions v ON v.id=r.revision
 WHERE r.id=$1 AND r.start_pending AND r.status IN ('starting','start_unknown')`, id).Scan(&raw, &input)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	r := runtime.RunV2{ID: id, Definition: raw, PassLimit: 40}
	if err = ir.Decode(input, &r.Input); err != nil {
		return err
	}
	// The SDK returns the existing execution when the start already succeeded.
	_, err = s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: runtime.Queue, WorkflowIDReusePolicy: enum.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, runtime.InterpretV2, r)
	if err != nil {
		_, _ = s.DB.ExecContext(ctx, "UPDATE runs SET status='start_unknown',detail=$2 WHERE id=$1 AND start_pending AND status='starting'", id, err.Error())
		return err
	}
	_, err = s.DB.ExecContext(ctx, `UPDATE runs SET start_pending=false,
 status=CASE WHEN status='start_unknown' THEN 'starting' ELSE status END,
 detail=CASE WHEN status='start_unknown' THEN '' ELSE detail END WHERE id=$1 AND start_pending`, id)
	return err
}

const pendingRecords = `SELECT id AS run_id,created AS updated FROM runs WHERE start_pending AND status IN ('starting','start_unknown') UNION ALL
 SELECT run_id,updated FROM questions q WHERE dirty AND EXISTS
 (SELECT FROM runs WHERE id=q.run_id AND NOT start_pending AND status NOT IN ('failed','canceled','rejected')) UNION ALL
 SELECT run_id,updated FROM reviews r WHERE (dirty OR (state->>'stage'='Asking' AND EXISTS (
 SELECT FROM question_wakes w WHERE w.run_id=r.question_id AND w.seq>r.consumed))) AND EXISTS
 (SELECT FROM runs WHERE id=r.run_id AND NOT start_pending AND status NOT IN ('failed','canceled','rejected'))`

func (s *server) wake(ctx context.Context, id string) error {
	var raw, input json.RawMessage
	var pending bool
	err := s.DB.QueryRowContext(ctx, `SELECT v.definition,r.input,r.start_pending FROM (`+pendingRecords+`) q JOIN runs r ON r.id=q.run_id JOIN revisions v ON v.id=r.revision WHERE q.run_id=$1`, id).Scan(&raw, &input, &pending)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if pending {
		return s.dispatchStart(ctx, id)
	}
	var v ir.Value
	if err = ir.Decode(input, &v); err != nil {
		return err
	}
	opts := client.StartWorkflowOptions{ID: id, TaskQueue: runtime.Queue, WorkflowIDReusePolicy: enum.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE}
	_, err = s.temporal.SignalWithStartWorkflow(ctx, id, "wake", true, opts, runtime.InterpretV2, runtime.RunV2{PassLimit: 40, ID: id, Definition: raw, Input: v})
	return err
}

// A closing workflow can consume a signal just before it exits. Redrive
// dirty records even after a successful signal until a read acknowledges it.
func (s *server) sweep() {
	for range time.Tick(5 * time.Second) {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		rows, err := s.DB.QueryContext(ctx, "SELECT run_id FROM ("+pendingRecords+") pending ORDER BY updated LIMIT 100")
		if err != nil {
			cancel()
			log.Print(err)
			continue
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			if err := s.wake(ctx, id); err != nil {
				log.Print(err)
			}
		}
		cancel()
	}
}
func (s *server) reviewEvent(w http.ResponseWriter, r *http.Request) {
	var e review.Change
	if err := read(w, r, &e); err != nil {
		fail(w, err)
		return
	}
	id := r.PathValue("id")
	fresh, err := review.Submit(r.Context(), s.DB, id, e)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	if fresh {
		if err = s.wake(r.Context(), id); err != nil {
			log.Print("wake pending: ", err)
		}
	}
	send(w, map[string]bool{"accepted": fresh})
}
func (s *server) questionEvent(w http.ResponseWriter, r *http.Request) {
	var e question.Event
	if err := read(w, r, &e); err != nil {
		fail(w, err)
		return
	}
	id := r.PathValue("id")
	fresh, err := question.Submit(r.Context(), s.DB, id, e)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	if fresh {
		if err = s.wake(r.Context(), id); err != nil {
			log.Print("wake pending: ", err)
		}
	}
	send(w, map[string]bool{"accepted": fresh})
}

func (s *server) selection(w http.ResponseWriter, r *http.Request) {
	var e runtime.Selection
	if err := read(w, r, &e); err != nil {
		fail(w, err)
		return
	}
	id := r.PathValue("id")
	var valid bool
	err := s.DB.QueryRowContext(r.Context(), `SELECT EXISTS(
 SELECT FROM runs r JOIN revisions v ON v.id=r.revision
 JOIN events t ON t.run_id=r.id, jsonb_array_elements(v.definition->'nodes') n
 WHERE r.id=$1 AND r.status='selecting' AND t.phase='selecting' AND t.step=$2
 AND t.step=(SELECT max(step) FROM events WHERE run_id=r.id)
 AND n->>'id'=t.payload->'call'->>'id' AND n->'signals' ? $3)`, id, e.Step, e.Event).Scan(&valid)
	if err != nil {
		fail(w, err)
		return
	}
	if !valid {
		http.Error(w, "invalid event or expired selection", 409)
		return
	}
	if err = s.temporal.SignalWorkflow(r.Context(), id, "", "selection", e); err != nil {
		fail(w, err)
		return
	}
	send(w, e)
}

func (s *server) interrupt(w http.ResponseWriter, r *http.Request) {
	var e struct {
		Event string `json:"event"`
	}
	if err := read(w, r, &e); err != nil {
		fail(w, err)
		return
	}
	id := r.PathValue("id")
	var valid bool
	err := s.DB.QueryRowContext(r.Context(), `SELECT EXISTS(
 SELECT FROM runs r JOIN revisions v ON v.id=r.revision
 WHERE r.id=$1 AND r.status NOT IN ('completed','failed','canceled','rejected') AND v.definition->'on' ? $2)`, id, e.Event).Scan(&valid)
	if err != nil {
		fail(w, err)
		return
	}
	if !valid {
		http.Error(w, "unknown interrupt or closed run", 409)
		return
	}
	if err = s.temporal.SignalWorkflow(r.Context(), id, "", "interrupt", e.Event); err != nil {
		fail(w, err)
		return
	}
	send(w, e)
}
