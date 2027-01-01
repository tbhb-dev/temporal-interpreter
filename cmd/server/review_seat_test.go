package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Force an actual SQL failure on either side of the panel runner.
// Two other approvals are present so the majority policy is observable.
func TestReviewSeatSave(t *testing.T) {
	for _, reject := range []string{"pending", "approve", "none"} {
		t.Run(reject, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			raw, err := os.ReadFile("../../examples/panel.json")
			must(err)
			rev, err := l.saveRaw(l.ctx, raw)
			must(err)
			input := ir.Value{Tag: "PanelSubject", Data: map[string]any{"subject": "review", "maker": "builder", "version": 7, "policy": "majority"}}
			record, err := review.New(input, "fixture")
			must(err)
			data, err := json.Marshal(input)
			must(err)
			state, err := json.Marshal(record)
			must(err)
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", l.queue, rev, data)
			l.exec("INSERT INTO reviews(run_id,state) VALUES($1,$2)", l.queue, state)
			ballot := ir.Value{Tag: "Ballot", Data: map[string]any{}}
			for _, seat := range []string{"codex", "claude", "agy"} {
				calls := 0
				run := func(context.Context, review.Record) (review.Reply, error) {
					calls++
					return review.Reply{Verdict: "approve", Note: seat}, nil
				}
				c := ir.Call{Activity: "PanelVote", ID: seat, Input: record.Snapshot()}
				if seat == "agy" {
					l.exec("ALTER TABLE reviews ADD CONSTRAINT stop_seat CHECK (state #>> '{votes,agy,verdict}' <> '" + reject + "')")
					_, err := review.Execute(l.ctx, l.DB, l.queue, c, run, nil)
					if reject == "none" {
						must(err)
					} else if err == nil || !strings.Contains(err.Error(), "stop_seat") {
						t.Fatal(err)
					}
					var saved string
					must(l.DB.QueryRowContext(l.ctx, "SELECT coalesce(state #>> '{votes,agy,verdict}','absent') FROM reviews WHERE run_id=$1", l.queue).Scan(&saved))
					t.Logf("after first delivery saved=%s calls=%d", saved, calls)
					if saved != map[string]string{"pending": "absent", "approve": "pending", "none": "approve"}[reject] || (calls == 0) != (reject == "pending") {
						t.Fatal(saved, calls)
					}
					l.exec("ALTER TABLE reviews DROP CONSTRAINT stop_seat")
				}
				out, err := review.Execute(l.ctx, l.DB, l.queue, c, run, nil)
				must(err)
				if calls != 1 {
					t.Fatal(seat, calls)
				}
				ballot.Data[seat] = out.Value.Data
			}
			tally := ir.Call{Activity: "TallyPanel", ID: "tally", Token: "tally", Input: ballot}
			result, err := review.Execute(l.ctx, l.DB, l.queue, tally, nil, nil)
			must(err)
			verdict := ballot.Data["agy"].(map[string]any)["verdict"]
			t.Logf("redelivery=%v result=%v", verdict, result.Value.Data)
			want, stage := "approve", "Finished"
			if reject == "approve" {
				want, stage = "unavailable", "Asking"
			}
			if verdict != want || result.Value.Data["stage"] != stage || result.Value.Data["counted"] != (stage == "Finished") {
				t.Fatal(result)
			}
		})
	}
}
