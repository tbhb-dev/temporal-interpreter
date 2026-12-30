package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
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
	p, err := ir.Compile(raw, question.Registry())
	if err != nil {
		return "", err
	}
	var obj map[string]any
	if err := ir.Decode(raw, &obj); err != nil {
		return "", err
	}
	b, err := json.Marshal(obj)
	if err != nil {
		return "", err
	}
	id := fmt.Sprintf("%x", sha256.Sum256(b))
	_, err = s.DB.ExecContext(ctx, "INSERT INTO revisions (id,name,definition) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING", id, p.Name(), b)
	return id, err
}

func (s *server) startV2(ctx context.Context, id, revision string, raw json.RawMessage, input ir.Value) error {
	p, err := ir.Compile(raw, question.Registry())
	if err != nil {
		return err
	}
	if _, err = p.Start(input, id, 0); err != nil {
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
	if _, err = tx.ExecContext(ctx, "INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, revision, b); err != nil {
		return err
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
	_, err = s.temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: runtime.Queue, WorkflowIDReusePolicy: enum.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE}, runtime.InterpretV2, runtime.RunV2{ID: id, Definition: raw, Input: input})
	if err != nil {
		_, _ = s.DB.ExecContext(context.WithoutCancel(ctx), "UPDATE runs SET status='start_unknown',detail=$2 WHERE id=$1 AND status='starting'", id, err.Error())
	}
	return err
}

func (s *server) wake(ctx context.Context, id string) error {
	var raw, input json.RawMessage
	err := s.DB.QueryRowContext(ctx, `SELECT v.definition,r.input FROM questions q JOIN runs r ON r.id=q.run_id JOIN revisions v ON v.id=r.revision WHERE q.run_id=$1 AND q.dirty`, id).Scan(&raw, &input)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var v ir.Value
	if err = ir.Decode(input, &v); err != nil {
		return err
	}
	opts := client.StartWorkflowOptions{ID: id, TaskQueue: runtime.Queue, WorkflowIDReusePolicy: enum.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE}
	_, err = s.temporal.SignalWithStartWorkflow(ctx, id, "wake", true, opts, runtime.InterpretV2, runtime.RunV2{ID: id, Definition: raw, Input: v})
	return err
}

// A closing workflow can consume a signal just before it exits. Redrive
// dirty records even after a successful signal until a read acknowledges it.
func (s *server) sweep() {
	for range time.Tick(5 * time.Second) {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		rows, err := s.DB.QueryContext(ctx, "SELECT run_id FROM questions WHERE dirty ORDER BY updated LIMIT 100")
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
