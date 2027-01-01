package main

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
)

// Swap attempt labels without changing either job ID or conclusion.
// The larger attempt is the fixture oracle, independent of arrival order.
func TestFinishAttempt(t *testing.T) {
	for _, first := range []int{0, 1} {
		for _, delay := range []bool{false, true} {
			var prior, digest string
			for _, latest := range []int{0, 1} {
				t.Run(fmt.Sprintf("first%d/delay%t/latest%d", first, delay, latest), func(t *testing.T) {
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
					head := strings.Repeat("c", 40)
					l.exec("INSERT INTO runs(id,revision,input) VALUES('pull-41-7',$1,'{}')", rev)
					l.exec("INSERT INTO pull_owners(run_id,number,head,closed) VALUES('pull-41-7',7,$1,false)", strings.Repeat("a", 40))
					l.exec("INSERT INTO pull_repairs(id,run_id,generation,head,status) SELECT 'fix',run_id,generation,head,'prepared' FROM pull_owners")
					l.exec("INSERT INTO pull_finishes(repair_id,status,commit_sha) VALUES('fix','published',$1)", head)
					calls := 0
					l.pulls = &pulls{revision: rev, subject: l.queue, required: map[string]bool{"slugify": true}, lookup: func(context.Context, pull.Observation) ([]pull.Snapshot, error) {
						calls++
						if calls == 1 && delay {
							return nil, fmt.Errorf("fixture lookup unavailable")
						}
						return []pull.Snapshot{{Number: 7, Head: head}}, nil
					}}
					l.secret = []byte("simulated-hook")
					handler := l.webhook()
					conclusions := []string{"success", "failure"}
					for _, i := range []int{first, 1 - first} {
						attempt := 1
						if i == latest {
							attempt = 2
						}
						body := fmt.Sprintf(`{"action":"completed","repository":{"id":41,"full_name":%q},"installation":{"id":1},"workflow_job":{"id":%d,"run_id":16,"run_attempt":%d,"head_sha":%q,"name":"slugify","conclusion":%q}}`, pull.Repository, 41+i, attempt, head, conclusions[i])
						d := simhub.Delivery{ID: fmt.Sprintf("hook-%d", i), Event: "workflow_job", Body: []byte(body)}
						req, err := d.Request("http://fixture/", l.secret)
						must(err)
						res := httptest.NewRecorder()
						handler.ServeHTTP(res, req)
						if res.Code != 202 {
							t.Fatal(res.Code)
						}
					}
					dispatch := func() {
						t.Helper()
						more, err := l.dispatchPull(l.ctx)
						must(err)
						if !more {
							t.Fatal("no ready delivery")
						}
					}
					dispatch()
					dispatch()
					winner := first
					if delay {
						winner = 1 - first
						l.exec("UPDATE pull_deliveries SET ready_at=now() WHERE error='GitHub lookup pending'")
						dispatch()
					}
					var normalized, hash, status, job string
					var jobs, finished int
					must(l.DB.QueryRowContext(l.ctx, `SELECT jsonb_agg(observation ORDER BY seq)::text,string_agg(digest,',' ORDER BY seq),
 count(*) FILTER (WHERE ready_at IS NULL),(SELECT count(*) FROM pull_inbox) FROM pull_deliveries`).Scan(&normalized, &hash, &finished, &jobs))
					must(l.DB.QueryRowContext(l.ctx, "SELECT status,ci_job FROM pull_finishes WHERE repair_id='fix'").Scan(&status, &job))
					t.Logf("lookups=%d inbox=%d receipt=%s/%s latest=%s", calls, jobs, status, job, conclusions[latest])
					if finished != 2 || jobs != 2 || status != "ci_"+conclusions[winner] || job != fmt.Sprintf("job/%d", 41+winner) {
						t.Fatal(status, job, finished, jobs)
					}
					if prior != "" && (normalized != prior || hash == digest) {
						t.Fatal("expected distinct payloads with identical observations")
					}
					prior, digest = normalized, hash
				})
			}
		}
	}
}

// Spend the first generation through the owner. Only the publication
// receipt is seeded. Ask what remains for a failure on the next head.
func TestFinishBudget(t *testing.T) {
	for _, mode := range []string{"success-only", "failure-first", "success-first"} {
		t.Run(mode, func(t *testing.T) {
			p := newSimPull(t)
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE disposition='refreshHead')")
			job := func(id, run int64, attempt int, state string) simhub.Step {
				return simhub.Step{Op: "job", Number: 7, ID: id, Run: run, Attempt: attempt, Name: "slugify", State: state}
			}
			p.drive(job(30, 15, 1, "failure"))
			p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE generation=1 AND status='prepared')")
			c := strings.Repeat("c", 40)
			if _, err := p.s.DB.ExecContext(p.ctx, "INSERT INTO pull_finishes(repair_id,status,commit_sha) SELECT id,'published',$1 FROM pull_repairs", c); err != nil {
				t.Fatal(err)
			}
			old, green := job(31, 16, 1, "failure"), job(32, 16, 2, "success")
			old.Drop = mode == "success-only"
			if mode == "success-first" {
				old.Delay = 100
			}
			p.drive(simhub.Step{Op: "push", Number: 7, SHA: c, Drop: true}, old, green, simhub.Step{Op: "advance", MS: 100})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='job/32' AND disposition='reconcile')")
			if !old.Drop {
				p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE generation=2 AND status='prepared')")
			}
			p.drive(simhub.Step{Op: "push", Number: 7, SHA: strings.Repeat("d", 40)}, job(33, 17, 1, "failure"))
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='job/33' AND disposition IS NOT NULL)")
			var status, key, action string
			var gens string
			var asked bool
			err := p.s.DB.QueryRowContext(p.ctx, `SELECT f.status,f.ci_job,i.disposition,o.question_id IS NOT NULL,
 (SELECT string_agg(generation::text,',' ORDER BY generation) FROM pull_repairs)
 FROM pull_finishes f,pull_inbox i JOIN pull_owners o USING(run_id) WHERE i.observation_id='job/33'`).Scan(&status, &key, &action, &asked, &gens)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("receipt=%s/%s generations=%s next=%s question=%t", status, key, gens, action, asked)
			receipt := "ci_success/job/32"
			if mode == "failure-first" {
				receipt = "ci_failure/job/31"
			}
			want, spent := "budgetExhausted", "1,2"
			if old.Drop {
				want, spent = "startFix", "1,3"
			}
			if status+"/"+key != receipt || action != want || gens != spent || asked != (!old.Drop) {
				t.Fatal("unexpected repair history")
			}
			p.close()
		})
	}
}
