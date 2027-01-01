package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
)

// Test-only counterpart to RecordOverlap. An operator explicitly chooses
// the successor. Neither event arrival nor step number decides ownership.
func TestRecordScope(t *testing.T) {
	for _, mode := range []string{"switch", "rollback", "lost-notice", "early", "promote"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			openQuestion(t, l.ctx, l.server, l.queue)
			l.exec(`ALTER TABLE runs ADD COLUMN active text NOT NULL DEFAULT 'L';
 ALTER TABLE events DROP CONSTRAINT events_pkey, ADD COLUMN execution text,
 ADD PRIMARY KEY(run_id,execution,step,phase)`)
			topic := "runs." + l.queue + ".events"
			sub, err := l.NATS.SubscribeSync(topic)
			must(err)
			defer sub.Unsubscribe()
			must(l.NATS.Flush())
			record := func(side string, switchOwner, rollback bool) []byte {
				t.Helper()
				e := runtime.Event{Run: l.queue, TemporalRun: side, Phase: "selecting", Detail: side}
				e.Call.ID = side
				e.Call.Step = 2
				e.Object = fmt.Sprintf("%s/%s/0002-selecting.json", l.queue, side)
				raw, err := json.Marshal(e)
				must(err)
				_, err = l.Objects.PutObject(l.ctx, "workflow-io", e.Object, bytes.NewReader(raw), int64(len(raw)), minio.PutObjectOptions{ContentType: "application/json"})
				must(err)
				tx, err := l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer tx.Rollback()
				if switchOwner {
					res, err := tx.ExecContext(l.ctx, "UPDATE runs SET active='R' WHERE id=$1 AND active='L'", l.queue)
					must(err)
					n, err := res.RowsAffected()
					must(err)
					if n != 1 {
						t.Fatal(n)
					}
				}
				res, err := tx.ExecContext(l.ctx, `WITH added AS (
 INSERT INTO events(run_id,execution,step,phase,payload) VALUES($1,$2,2,'selecting',$3)
 ON CONFLICT DO NOTHING RETURNING run_id,execution,phase)
 UPDATE runs SET detail=execution,status=phase FROM added WHERE id=run_id AND active=execution`, l.queue, side, raw)
				must(err)
				n, err := res.RowsAffected()
				must(err)
				if switchOwner && mode == "promote" && n == 0 {
					res, err = tx.ExecContext(l.ctx, `UPDATE runs SET detail=payload->>'detail',status=phase FROM events
 WHERE id=$1 AND run_id=id AND execution=active AND step=2 AND phase='selecting' AND payload=$2::jsonb`, l.queue, raw)
					must(err)
					n, err = res.RowsAffected()
					must(err)
				}
				if rollback {
					must(tx.Rollback())
					return nil
				}
				must(tx.Commit())
				if n == 0 {
					return nil
				}
				return raw
			}
			left := record("L", false, false)
			if mode == "early" || mode == "promote" {
				if record("R", false, false) != nil {
					t.Fatal("inactive result announced")
				}
			}
			right := record("R", true, mode == "rollback")
			if left == nil || (right == nil) != (mode == "rollback" || mode == "early") {
				t.Fatal("unexpected notification eligibility")
			}
			if record("L", false, false) != nil {
				t.Fatal("duplicate left")
			}
			if right != nil {
				if mode != "lost-notice" {
					must(l.NATS.Publish(topic, right))
				}
				if record("R", false, false) != nil {
					t.Fatal("duplicate right")
				}
			}
			must(l.NATS.Publish(topic, left))
			must(l.NATS.Flush())
			var active, detail string
			var count int
			must(l.DB.QueryRowContext(l.ctx, "SELECT active,detail,(SELECT count(*) FROM events WHERE run_id=$1) FROM runs WHERE id=$1", l.queue).Scan(&active, &detail, &count))
			var received, matching string
			messages := 1
			if right != nil && mode != "lost-notice" {
				messages++
			}
			for range messages {
				msg, err := sub.NextMsg(5 * time.Second)
				must(err)
				var e runtime.Event
				must(json.Unmarshal(msg.Data, &e))
				received += e.TemporalRun
				if e.TemporalRun == active {
					matching += e.TemporalRun
				}
			}
			for _, side := range []string{"L", "R"} {
				obj, err := l.Objects.GetObject(l.ctx, "workflow-io", fmt.Sprintf("%s/%s/0002-selecting.json", l.queue, side), minio.GetObjectOptions{})
				must(err)
				var e runtime.Event
				must(json.NewDecoder(obj).Decode(&e))
				must(obj.Close())
				if e.TemporalRun != side {
					t.Fatal(e)
				}
			}
			t.Logf("owner=%s detail=%s rows=%d arrivals=%s matching=%q", active, detail, count, received, matching)
			want, rows, arrivals, match := "R", 2, "RL", "R"
			if mode == "rollback" {
				want, rows, arrivals, match = "L", 1, "L", "L"
			}
			if mode == "lost-notice" || mode == "early" {
				arrivals, match = "L", ""
			}
			wantDetail := want
			if mode == "early" {
				wantDetail = "L"
			}
			if active != want || detail != wantDetail || count != rows || received != arrivals || matching != match {
				t.Fatal(mode)
			}
		})
	}
}
