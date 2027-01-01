package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
)

// Model two executions recording a different prompt at the same step.
// Record writes the object before SQL and publishes to NATS after commit.
func TestRecordOverlap(t *testing.T) {
	for _, tc := range []struct{ mode, sql, detail, notifications string }{
		{"serial", "L", "R", "LR"},
		{"blocked", "R", "L", "RL"},
		{"rejected", "L", "L", "L"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			openQuestion(t, l.ctx, l.server, l.queue)
			sub, err := l.NATS.SubscribeSync("runs." + l.queue + ".events")
			must(err)
			defer sub.Unsubscribe()
			must(l.NATS.Flush())
			record := func(side string) error {
				e := runtime.Event{Run: l.queue, TemporalRun: side, Phase: "selecting", Detail: side}
				e.Call.ID = side
				e.Call.Step = 2
				return l.Record(l.ctx, e)
			}
			if tc.mode == "blocked" {
				l.exec(`CREATE TABLE pause_left(n int);
 CREATE FUNCTION hold_left() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN INSERT INTO pause_left VALUES(1); RETURN NEW; END $$;
 CREATE TRIGGER hold_left BEFORE INSERT ON events FOR EACH ROW
 WHEN (NEW.payload->>'temporalRun'='L') EXECUTE FUNCTION hold_left()`)
				gate, err := l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer gate.Rollback()
				_, err = gate.ExecContext(l.ctx, "LOCK TABLE pause_left IN ACCESS EXCLUSIVE MODE")
				must(err)
				done := make(chan error, 1)
				go func() { done <- record("L") }()
				for {
					var blocked bool
					must(gate.QueryRowContext(l.ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE
 relation='pause_left'::regclass AND NOT granted AND pg_backend_pid()=ANY(pg_blocking_pids(pid)))`).Scan(&blocked))
					if blocked {
						break
					}
					select {
					case err := <-done:
						t.Fatal("left did not block", err)
					case <-time.After(10 * time.Millisecond):
					}
				}
				must(record("R"))
				must(gate.Commit())
				must(<-done)
			} else {
				must(record("L"))
				if tc.mode == "rejected" {
					l.exec("ALTER TABLE events ADD CONSTRAINT reject_right CHECK (payload->>'temporalRun'<>'R')")
					if err := record("R"); err == nil || !strings.Contains(err.Error(), "reject_right") {
						t.Fatal(err)
					}
				} else {
					must(record("R"))
				}
			}
			must(l.NATS.Flush())
			var notifications string
			for range tc.notifications {
				msg, err := sub.NextMsg(5 * time.Second)
				must(err)
				var sent runtime.Event
				must(json.Unmarshal(msg.Data, &sent))
				notifications += sent.TemporalRun
			}
			n, _, err := sub.Pending()
			must(err)
			var detail, key, sql string
			must(l.DB.QueryRowContext(l.ctx, `SELECT detail,payload->>'object',payload->>'temporalRun'
 FROM runs JOIN events ON runs.id=events.run_id WHERE runs.id=$1 AND step=2 AND phase='selecting'`, l.queue).Scan(&detail, &key, &sql))
			obj, err := l.Objects.GetObject(l.ctx, "workflow-io", key, minio.GetObjectOptions{})
			must(err)
			defer obj.Close()
			var stored runtime.Event
			must(json.NewDecoder(obj).Decode(&stored))
			t.Logf("SQL=%s detail=%s object=%s notifications=%s", sql, detail, stored.TemporalRun, notifications)
			if sql != tc.sql || detail != tc.detail || stored.TemporalRun != "R" || notifications != tc.notifications || n != 0 {
				t.Fatal(tc.mode, n)
			}
		})
	}
}
