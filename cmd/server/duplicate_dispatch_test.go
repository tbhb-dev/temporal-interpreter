package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Allocate delivery 1 but let 2 commit first. Two dispatchers can then
// own different delivery rows for the same normalized observation.
func TestDuplicateDispatch(t *testing.T) {
	for _, mode := range []string{"serial", "stale-first", "overlap", "lock-first", "new-owner"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			raw, err := os.ReadFile("../../examples/pull-events.json")
			must(err)
			rev, err := l.saveRaw(l.ctx, raw)
			must(err)
			a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
			o := pull.Observation{Repository: 41, Number: 7, Kind: "JobCompleted", Key: "job/42", Job: "slugify", SHA: b, Conclusion: "failure", Failed: true}
			id := o.Owner(7)
			body, err := json.Marshal(o)
			must(err)
			if mode != "new-owner" {
				l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,'{}')", id, rev)
				l.exec("INSERT INTO pull_owners(run_id,number,head,closed) VALUES($1,7,$2,false)", id, a)
			}
			if mode == "lock-first" {
				// Serialize before the duplicate SELECT for an existing owner.
				l.exec(`CREATE FUNCTION lock_owner() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM 1 FROM pull_owners WHERE run_id=NEW.id FOR UPDATE; RETURN NEW; END $$;
 CREATE TRIGGER serialize_owner BEFORE INSERT ON runs FOR EACH ROW EXECUTE FUNCTION lock_owner()`)
			}
			var lookups atomic.Int32
			l.pulls = &pulls{revision: rev, subject: l.queue, required: map[string]bool{"slugify": true}, lookup: func(context.Context, pull.Observation) ([]pull.Snapshot, error) {
				head := b
				n := lookups.Add(1)
				if n == 2 && mode != "stale-first" || n == 1 && mode == "stale-first" {
					head = a
				}
				return []pull.Snapshot{{Number: 7, Head: head}}, nil
			}}
			serial := mode == "serial" || mode == "stale-first"
			if !serial {
				// Hold the high delivery after Enqueue and before commit.
				l.exec(`CREATE TABLE finish_gate(id int);
 CREATE FUNCTION hold_high() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN INSERT INTO finish_gate VALUES(1); RETURN NEW; END $$;
 CREATE TRIGGER pause_high BEFORE UPDATE ON pull_deliveries FOR EACH ROW WHEN (OLD.delivery='high') EXECUTE FUNCTION hold_high()`)
			}
			low, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer low.Rollback()
			_, err = low.ExecContext(l.ctx, "INSERT INTO pull_deliveries(delivery,digest,observation) VALUES('low','fixture',$1)", body)
			must(err)
			l.exec("INSERT INTO pull_deliveries(delivery,digest,observation) VALUES('high','fixture',$1)", body)
			dispatch := func() error {
				_, err := l.dispatchPull(l.ctx)
				return err
			}
			if serial {
				must(dispatch())
				must(low.Commit())
				must(dispatch())
			} else {
				gate, err := l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer gate.Rollback()
				_, err = gate.ExecContext(l.ctx, "LOCK TABLE finish_gate IN ACCESS EXCLUSIVE MODE")
				must(err)
				var pid, high int
				must(gate.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
				must(l.DB.PingContext(l.ctx))
				done := make(chan error, 2)
				go func() { done <- dispatch() }()
				waitForBlockedWriter(t, l.ctx, gate, pid)
				must(gate.QueryRowContext(l.ctx, "SELECT pid FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid))", pid).Scan(&high))
				must(low.Commit())
				go func() { done <- dispatch() }()
				waitForBlockedWriter(t, l.ctx, gate, high)
				must(gate.Commit())
				must(<-done)
				must(<-done)
			}
			var head, observed string
			var generation, recorded, rows, finished int
			must(l.DB.QueryRowContext(l.ctx, `SELECT o.head,o.generation,i.input->'data'->>'head',i.generation,
 (SELECT count(*) FROM pull_inbox),(SELECT count(*) FROM pull_deliveries WHERE ready_at IS NULL)
 FROM pull_owners o JOIN pull_inbox i USING(run_id)`).Scan(&head, &generation, &observed, &recorded, &rows, &finished))
			want, gen, inputHead := b, 2, b
			if mode == "stale-first" {
				want, gen, inputHead = a, 1, a
			}
			if mode == "overlap" {
				want, gen = a, 3
			}
			if mode == "new-owner" {
				gen = 1
			}
			t.Logf("lookups=%d finished=%d rows=%d inbox=%.1s/%d owner=%.1s/%d", lookups.Load(), finished, rows, observed, recorded, head, generation)
			if lookups.Load() != 2 || finished != 2 || rows != 1 || observed != inputHead || head != want || generation != gen || recorded != min(2, gen) {
				t.Fatal("unexpected delivery state")
			}
			// A fresh lookup with the same observation ID still hits dedup.
			l.exec("INSERT INTO pull_deliveries(delivery,digest,observation) VALUES('again','fixture',$1)", body)
			must(dispatch())
			turn, err := l.NextPull(l.ctx, id)
			must(err)
			if lookups.Load() != 3 || turn.Head != want || turn.Generation != gen || turn.Superseded != (mode == "overlap") || turn.Input.Data["checked"] != b || turn.Input.Data["required"] != true || turn.Input.Data["failed"] != true {
				t.Fatal(turn)
			}
			if mode == "overlap" || mode == "stale-first" {
				o.Key = "job/43"
				fresh, err := json.Marshal(o)
				must(err)
				l.exec("INSERT INTO pull_deliveries(delivery,digest,observation) VALUES('fresh','fixture',$1)", fresh)
				must(dispatch())
				turn, err = l.NextPull(l.ctx, id)
				must(err)
				if turn.Head != b || turn.Generation != gen+1 || !turn.Superseded {
					t.Fatal(turn)
				}
				var freshGen int
				must(l.DB.QueryRowContext(l.ctx, "SELECT generation FROM pull_inbox WHERE observation_id=$1", o.Key).Scan(&freshGen))
				if freshGen != gen+1 {
					t.Fatal(freshGen)
				}
			}

		})
	}
}
