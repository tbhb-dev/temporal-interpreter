package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// Start after the publication intent committed. All schedules receive
// the same matching CI job and end at the same open candidate head.
func TestFinishOrder(t *testing.T) {
	l := newLab(t)
	raw, err := os.ReadFile("../../examples/pull-events.json")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := l.saveRaw(l.ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	a, c := strings.Repeat("a", 40), strings.Repeat("c", 40)
	for i, tc := range []struct {
		order, status string
		asked         bool
	}{
		{"ack push job", "ci_success", false},
		{"push ack job", "ci_success", false},
		{"push job ack", "ci_success", false},
		{"lost push job", "blocked", true},
		{"push lost job", "superseded", false},
		{"push job lost", "ci_success", false},
		{"lost push lost job", "superseded", true},
		{"lost job", "blocked", true},
		{"job lost", "ci_success", false},
		{"push rewind reuse job", "ci_success", false},
		{"push rewind different job", "ci_success", false},
	} {
		t.Run(tc.order, func(t *testing.T) {
			obs := pull.Observation{Repository: int64(i + 1), Number: 7}
			run := obs.Owner(7)
			repair := "fix-" + run
			var delivery int
			enqueue := func(kind, head string) {
				t.Helper()
				o := obs
				delivery++
				o.Kind, o.SHA, o.Key = kind, head, fmt.Sprintf("%s/%s/%d", run, kind, delivery)
				if kind == "JobCompleted" {
					o.Job, o.Conclusion = "slugify", "success"
				}
				body, err := json.Marshal(o)
				if err != nil {
					t.Fatal(err)
				}
				tx, err := l.DB.BeginTx(l.ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback()
				var seq int64
				if err := tx.QueryRowContext(l.ctx, "INSERT INTO pull_deliveries(delivery,digest,observation,ready_at) VALUES ($1,'fixture',$2,NULL) RETURNING seq", o.Key, body).Scan(&seq); err != nil {
					t.Fatal(err)
				}
				if _, err := pull.Enqueue(l.ctx, tx, rev, seq, o, pull.Snapshot{Number: 7, Head: head}, true); err != nil {
					t.Fatal(err)
				}
				if err := tx.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			enqueue("Pushed", a)
			reserve := func(id, commit string) {
				l.exec("INSERT INTO pull_repairs(id,run_id,generation,head,status) SELECT $1,run_id,generation,head,'prepared' FROM pull_owners WHERE run_id=$2", id, run)
				l.exec("INSERT INTO pull_finishes(repair_id,status,commit_sha) VALUES($1,'publishing',$2)", id, commit)
			}
			reserve(repair, c)
			second := ""
			for _, action := range strings.Fields(tc.order) {
				switch action {
				case "job":
					enqueue("JobCompleted", c)
				case "push":
					enqueue("Pushed", c)
				case "rewind":
					enqueue("Pushed", a)
				case "reuse", "different":
					second = action
					candidate := c
					if action == "different" {
						candidate = strings.Repeat("d", 40)
					}
					reserve(repair+"-second", candidate)
				case "ack", "lost":
					reason := ""
					if action == "lost" {
						reason = "Publication unconfirmed."
					}
					if err := l.EndDelivery(l.ctx, repair, reason); err != nil {
						t.Fatal(err)
					}
				}
			}
			var status, job, head string
			var attached bool
			var jobs int
			err := l.DB.QueryRowContext(l.ctx, `SELECT f.status,coalesce(f.ci_job,''),o.head,o.question_id IS NOT NULL,
 (SELECT count(*) FROM pull_inbox WHERE run_id=o.run_id AND input->>'tag'='JobCompleted')
 FROM pull_finishes f JOIN pull_repairs r ON r.id=f.repair_id JOIN pull_owners o USING(run_id)
 WHERE f.repair_id=$1`, repair).Scan(&status, &job, &head, &attached, &jobs)
			if err != nil || status != tc.status || (job != "") != (status == "ci_success") || head != c || attached || jobs != 1 {
				t.Fatal(status, job, head, attached, jobs, err)
			}
			if second != "" {
				var got, linked string
				var gen int
				err := l.DB.QueryRowContext(l.ctx, `SELECT f.status,coalesce(f.ci_job,''),r.generation FROM pull_finishes f JOIN pull_repairs r ON r.id=f.repair_id WHERE f.repair_id=$1`, repair+"-second").Scan(&got, &linked, &gen)
				if err != nil || gen != 3 {
					t.Fatal(gen, err)
				}
				if second == "reuse" && (got != "ci_success" || linked != job) || second == "different" && (got != "publishing" || linked != "") {
					t.Fatal(got, linked, job)
				}
				t.Logf("second=%s sameJob=%t", got, linked == job)
			}
			var state []byte
			if err := l.DB.QueryRowContext(l.ctx, "SELECT coalesce((SELECT state FROM questions WHERE run_id=$1),'{}')", "operator-"+run+"-1").Scan(&state); err != nil {
				t.Fatal(err)
			}
			var q question.Record
			if err := json.Unmarshal(state, &q); err != nil || q.Drop != tc.asked {
				t.Fatal(q, err)
			}
			t.Logf("finish=%s jobInInbox=%d linkedCI=%t withdrawnRequest=%t", status, jobs, job != "", q.Drop)
		})
	}
}
