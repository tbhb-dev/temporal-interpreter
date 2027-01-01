package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

func TestLateVersion(t *testing.T) {
	for _, mode := range []string{"build", "judge", "escalate", "judge-first", "build-first"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			build := mode == "build" || mode == "build-first"
			before := mode == "judge-first" || mode == "build-first"
			path, op := "review", "Judge"
			input := ir.Value{Tag: "Subject", Data: map[string]any{"subject": "fixture", "maker": "builder", "version": 1}}
			if build {
				path, op = "factory", "BuildPatch"
				input = ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}
			}
			raw, err := os.ReadFile("../../examples/" + path + ".json")
			must(err)
			rev, err := l.saveRaw(l.ctx, raw)
			must(err)
			r, err := review.New(input, "fixture")
			must(err)
			if build {
				must(r.ApplyPatch("FetchIssue", review.Evidence{Title: "fixture", Attempts: 1}, nil))
			} else {
				must(r.Apply("ChooseReviewer", review.Reply{}, 0))
			}
			data, err := json.Marshal(input)
			must(err)
			state, err := json.Marshal(r)
			must(err)
			l.exec("INSERT INTO runs(id,revision,input,status) VALUES($1,$2,$3,'running')", id, rev, data)
			l.exec("INSERT INTO reviews(run_id,state,dirty) VALUES($1,$2,false)", id, state)
			c := ir.Call{Activity: op, Token: "first", Input: r.Snapshot()}
			change := review.Change{ID: "push", Version: 2}
			pending := func() bool {
				var found bool
				must(l.DB.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM ("+pendingRecords+") q WHERE run_id=$1)", id).Scan(&found))
				return found
			}
			advance := func() {
				ok, err := review.Submit(l.ctx, l.DB, id, change)
				must(err)
				if !ok || !pending() {
					t.Fatal("change not eligible for wake")
				}
			}
			interrupt := func() {
				if mode == "escalate" {
					retry := c
					retry.Token = "replacement"
					out, err := review.Execute(l.ctx, l.DB, id, retry, nil, nil)
					must(err)
					if !out.Superseded {
						t.Fatal(out)
					}
				}
				if !before {
					advance()
				}
			}
			// The runner is outside the reservation transaction. Insert the
			// invalidation here and discard the Activity result after commit.
			out, err := review.Execute(l.ctx, l.DB, id, c, func(context.Context, review.Record) (review.Reply, error) {
				interrupt()
				return review.Reply{AgentRun: "turn-1", Verdict: "approve"}, nil
			}, func(context.Context, review.Record) (review.Evidence, error) {
				interrupt()
				return review.Evidence{Round: review.Round{Source: "fixture", Digest: "v1", Patch: "v1"}}, nil
			})
			must(err)
			if before {
				advance()
			}
			if ok, err := review.Submit(l.ctx, l.DB, id, change); err != nil || ok {
				t.Fatal(ok, err)
			}
			var dirty bool
			must(l.DB.QueryRowContext(l.ctx, "SELECT state,dirty FROM reviews WHERE run_id=$1", id).Scan(&state, &dirty))
			var final review.Record
			must(json.Unmarshal(state, &final))
			eligible := pending()
			t.Logf("superseded=%t dirty=%t eligible=%t reviewer=%s verdict=%s agent=%s", out.Superseded, dirty, eligible, final.Reviewer, final.Verdict, final.AgentRun)
			if final.Stage != "Outdated" || final.Current != 2 || final.Counted || dirty != (build || before) || eligible != dirty || out.Superseded != (build && !before) {
				t.Fatal(final)
			}
			if build {
				if (len(final.Factory.Rounds) == 1) != before || (final.Factory.Pending == "") != before {
					t.Fatal(final.Factory)
				}
			} else if final.AgentRun != "turn-1" || final.Verdict != "approve" || final.PendingJudge != "" || (final.Reviewer == "operator") != (mode == "escalate") {
				t.Fatal(final)
			}
		})
	}
}
