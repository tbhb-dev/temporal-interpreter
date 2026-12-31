package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// Every pass gets new slots. Only the durable inbox, trace offset and repair
// reservations survive a lost worker, missed wake or Continue-As-New.
type PullTurn struct {
	ID, Head, Repair, Finish string
	Seq                      int64
	Generation, Offset       int
	Closed, Superseded       bool
	Input                    ir.Value
}

func (s *Store) NextPull(ctx context.Context, id string) (PullTurn, error) {
	t := PullTurn{ID: id}
	var raw []byte
	var status string
	err := s.DB.QueryRowContext(ctx, `SELECT o.head,o.generation,o.step,o.closed,
 coalesce(i.seq,0),coalesce(i.generation<>o.generation,false),i.input,
 coalesce(r.id,''),coalesce(r.status,''),coalesce(f.repair_id,'')
 FROM pull_owners o LEFT JOIN LATERAL
 (SELECT * FROM pull_inbox WHERE run_id=o.run_id AND disposition IS NULL ORDER BY seq LIMIT 1) i ON true
 LEFT JOIN pull_repairs r ON r.run_id=o.run_id AND r.generation=o.generation LEFT JOIN pull_finishes f ON f.repair_id=r.id AND f.status='queued' WHERE o.run_id=$1`, id).Scan(&t.Head, &t.Generation, &t.Offset, &t.Closed, &t.Seq, &t.Superseded, &raw, &t.Repair, &status, &t.Finish)
	if err != nil {
		return t, err
	}
	if t.Seq != 0 {
		if err = ir.Decode(raw, &t.Input); err != nil {
			return t, err
		}
		if _, ok := t.Input.Data["repairOpen"]; ok {
			t.Input.Data["repairOpen"] = t.Repair != ""
		}
	}
	if status != "reserved" {
		t.Repair = ""
	}
	return t, nil
}

// Run the same checked routes, bindings and guards used by Studio. This host
// admits a pure routing graph. Only the commit activity can reserve work.
func routePull(p *ir.Program, t PullTurn) ([]Event, error) {
	state, err := p.Start(t.Input, t.ID, t.Offset)
	if err != nil {
		return nil, err
	}
	var events []Event
	for !state.Done() {
		c, err := p.Current(state)
		if err != nil {
			return nil, err
		}
		if c.Kind != "branch" && c.Kind != "end" {
			return nil, fmt.Errorf("unexpected pull action %s", c.Kind)
		}
		var inspection ir.Inspection
		tr, err := p.Step(state, c.Token, c.Input, false, &inspection)
		if err != nil {
			return nil, err
		}
		e := Event{Run: t.ID, Call: c.Invocation, Output: &c.Input, Next: tr.Next, Route: tr.Route, Phase: "advanced", Decisions: inspection.Decisions, Sources: tr.Sources}
		if state.Done() {
			e.Phase = "completed"
		}
		events = append(events, e)
	}
	return events, nil
}

func pullContext(ctx workflow.Context) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 15 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 4}})
}

func PullOwner(ctx workflow.Context, id string, definition json.RawMessage) error {
	p, err := ir.Compile(definition, ir.Registry{})
	if err != nil {
		return err
	}
	ctx = pullContext(ctx)
	var store *Store
	wake := workflow.GetSignalChannel(ctx, "wake")
	var finish workflow.ChildWorkflowFuture
	for pass := 0; pass < 40 || finish != nil; pass++ {
		for wake.ReceiveAsync(nil) {
		}
		var t PullTurn
		if err = workflow.ExecuteActivity(ctx, store.NextPull, id).Get(ctx, &t); err != nil {
			return err
		}
		switch {
		case t.Repair != "":
			childCtx := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{WorkflowID: t.Repair})
			if err = workflow.ExecuteChildWorkflow(childCtx, PullRepair, t.Repair).Get(ctx, nil); err != nil {
				return err
			}
		case t.Seq != 0:
			events, err := routePull(p, t)
			if err != nil {
				return err
			}
			if err = workflow.ExecuteActivity(ctx, store.CommitPull, t, events).Get(ctx, nil); err != nil {
				return err
			}
		case t.Closed:
			return nil
		case t.Finish != "" && finish == nil:
			// An explicit operator grant starts a child. Keep processing pushes
			// and review evidence while its agent activities are outstanding.
			childCtx := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{WorkflowID: t.Finish + "-delivery"})
			finish = workflow.ExecuteChildWorkflow(childCtx, DeliverRepair, t.Finish)
			fallthrough
		default:
			sel := workflow.NewSelector(ctx)
			if finish != nil {
				sel.AddFuture(finish, func(f workflow.Future) {
					err = f.Get(ctx, nil)
					finish = nil
				})
			}
			sel.AddReceive(wake, func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(ctx, nil) })
			sel.AddReceive(ctx.Done(), func(workflow.ReceiveChannel, bool) {})
			sel.Select(ctx)
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	return workflow.NewContinueAsNewError(ctx, PullOwner, id, definition)
}

func PullRepair(ctx workflow.Context, repair string) (string, error) {
	var store *Store
	var status string
	err := workflow.ExecuteActivity(pullContext(ctx), store.PrepareRepair, repair).Get(ctx, &status)
	return status, err
}

func (s *Store) CommitPull(ctx context.Context, t PullTurn, events []Event) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var gen, step int
	var closed bool
	err = tx.QueryRowContext(ctx, `SELECT o.generation,o.step,o.closed FROM pull_owners o JOIN pull_inbox i USING(run_id)
 WHERE o.run_id=$1 AND i.seq=$2 AND i.disposition IS NULL FOR UPDATE OF o`, t.ID, t.Seq).Scan(&gen, &step, &closed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} // lost completion acknowledgement
	if err != nil {
		return err
	}
	if gen != t.Generation || step != t.Offset {
		return nil
	} // reread before committing
	last := events[len(events)-1]
	action := last.Call.ID
	var repair string
	var reason []byte
	switch {
	case t.Superseded:
		action = "superseded"
	case closed:
		action = "confirmClosure"
	case action == "startFix" || action == "attachEvidence":
		repair = fmt.Sprintf("%s-fix-%d", t.ID, gen)
		reason, err = json.Marshal(last.Call.Input)
		if err != nil {
			return err
		}
		if action == "startFix" {
			var spent int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM pull_repairs WHERE run_id=$1", t.ID).Scan(&spent); err != nil {
				return err
			}
			if spent >= 2 {
				action = "budgetExhausted"
				if err = askPull(ctx, tx, t.ID, gen, t.Head, "Two repair generations have already been spent. Inspect the current failure and decide how to proceed."); err != nil {
					return err
				}
				repair = ""
			} else {
				if _, err = tx.ExecContext(ctx, "INSERT INTO pull_repairs(id,run_id,generation,head) VALUES($1,$2,$3,$4)", repair, t.ID, gen, t.Head); err != nil {
					return err
				}
			}
		}
	}
	for _, e := range events {
		e.attachRun(ctx)
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO events(run_id,step,phase,payload) VALUES($1,$2,$3,$4)", t.ID, e.Call.Step, e.Phase, b); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE pull_inbox SET disposition=$3,repair_id=nullif($4,''),reason=$5,first_step=$6 WHERE run_id=$1 AND seq=$2`, t.ID, t.Seq, action, repair, reason, events[0].Call.Step); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE pull_owners SET step=$2 WHERE run_id=$1", t.ID, last.Call.Step); err != nil {
		return err
	}
	status := "sleeping"
	if closed {
		status = "completed"
	}
	raw, err := json.Marshal(t.Input)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE runs SET status=$2,detail=$3,input=$4 WHERE id=$1", t.ID, status, action, raw); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	_ = s.NATS.Publish("runs."+t.ID+".events", []byte(action))
	return nil
}

// One durable fixture child per reservation. Subsequent reasons stay attached
// to the same request in pull_inbox, even after the child finishes.
func (s *Store) PrepareRepair(ctx context.Context, id string) (string, error) {
	var status string
	err := s.DB.QueryRowContext(ctx, `UPDATE pull_repairs r SET status='prepared',
 result=jsonb_build_object('provider','fixture','head',r.head,'reason',i.reason)
 FROM pull_owners o,pull_inbox i WHERE r.id=$1 AND r.status='reserved'
 AND o.run_id=r.run_id AND o.generation=r.generation AND NOT o.closed
 AND i.repair_id=r.id AND i.disposition='startFix' RETURNING r.status`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.DB.QueryRowContext(ctx, "SELECT status FROM pull_repairs WHERE id=$1", id).Scan(&status)
	}
	return status, err
}

func askPull(ctx context.Context, tx *sql.Tx, run string, gen int, head, reason string) error {
	id := fmt.Sprintf("operator-%s-%d", run, gen)
	if err := question.Open(ctx, tx, id, fmt.Sprintf("Repair %s at %s", run, head), reason); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "UPDATE pull_owners SET question_id=$1 WHERE run_id=$2 AND generation=$3", id, run, gen)
	return err
}
