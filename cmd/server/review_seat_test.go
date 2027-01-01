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
			record := seedSeatReview(l, must)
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

func seedSeatReview(l *lab, must func(error)) review.Record {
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
	l.exec("INSERT INTO runs(id,revision,input,status) VALUES($1,$2,$3,'running')", l.queue, rev, data)
	l.exec("INSERT INTO reviews(run_id,state) VALUES($1,$2)", l.queue, state)
	return record
}

// Re-deliver the original seat call on both sides of version retirement.
func TestReviewSeatRetire(t *testing.T) {
	for _, mode := range []string{"settled", "late", "canceled", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			record := seedSeatReview(l, must)
			c := ir.Call{ID: "agy", Activity: "PanelVote", Input: record.Snapshot()}
			change := review.Change{ID: "push", Version: 8}
			advance := func(want bool) {
				ok, err := review.Submit(l.ctx, l.DB, l.queue, change)
				must(err)
				if ok != want {
					t.Fatal(ok)
				}
			}
			calls := 0
			repeat := func(want string) {
				t.Helper()
				out, err := review.Execute(l.ctx, l.DB, l.queue, c, func(context.Context, review.Record) (review.Reply, error) {
					calls++
					return review.Reply{Verdict: "changes"}, nil
				}, nil)
				if want == "stale" {
					if err == nil || err.Error() != "stale panel reservation" {
						t.Fatal(out, err)
					}
					return
				}
				must(err)
				if out.Value.Data["verdict"] != want {
					t.Fatal(out, want)
				}
			}
			ctx, cancel := context.WithCancel(l.ctx)
			defer cancel()
			_, err := review.Execute(ctx, l.DB, l.queue, c, func(context.Context, review.Record) (review.Reply, error) {
				calls++
				if mode == "duplicate" {
					repeat("unavailable")
				}
				if mode != "settled" {
					advance(true)
				}
				if mode == "late" {
					repeat("stale")
				}
				if mode == "canceled" {
					cancel()
				}
				return review.Reply{Verdict: "approve"}, nil
			}, nil)
			want := "approve"
			switch mode {
			case "settled":
				must(err)
				advance(true)
			case "late":
				must(err)
			case "canceled":
				if err != context.Canceled {
					t.Fatal(err)
				}
				want = "pending"
			case "duplicate":
				if err == nil || err.Error() != "seat already settled" {
					t.Fatal(err)
				}
				want = "unavailable"
			}
			advance(false)
			for range 2 {
				if want == "pending" {
					repeat("stale")
				} else {
					repeat(want)
				}
			}
			var raw []byte
			var pending bool
			must(l.DB.QueryRowContext(l.ctx, "SELECT state,EXISTS(SELECT FROM ("+pendingRecords+") q WHERE run_id=$1) FROM reviews WHERE run_id=$1", l.queue).Scan(&raw, &pending))
			must(json.Unmarshal(raw, &record))
			t.Logf("seat=%s stage=%s counted=%t wake=%t calls=%d", record.Votes["agy"].Verdict, record.Stage, record.Counted, pending, calls)
			if record.Votes["agy"].Verdict != want || record.Stage != "Outdated" || record.Current != 8 || record.Counted || !pending || calls != 1 {
				t.Fatal(record)
			}
		})
	}
}
