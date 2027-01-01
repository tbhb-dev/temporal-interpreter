package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// Contrast the first answer with a replacement on the same detached Question.
func TestPullQuestionWithdrawal(t *testing.T) {
	for _, mode := range []string{"first-pending", "replacement-pending", "replacement-late", "same-head"} {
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
			enqueue := func(key, head string) string {
				t.Helper()
				o := pull.Observation{Repository: 42, Number: 7, Key: key, Kind: "Pushed", SHA: head}
				data, err := json.Marshal(o)
				must(err)
				tx, err := l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer tx.Rollback()
				var seq int64
				must(tx.QueryRowContext(l.ctx, "INSERT INTO pull_deliveries(delivery,digest,observation,ready_at) VALUES($1,'fixture',$2,NULL) RETURNING seq", key, data).Scan(&seq))
				id, err := pull.Enqueue(l.ctx, tx, rev, seq, o, pull.Snapshot{Number: 7, Head: head}, true)
				must(err)
				must(tx.Commit())
				return id
			}
			a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
			owner := enqueue("first", a)
			id := "operator-" + owner + "-1"
			open := func(key, head string) {
				t.Helper()
				tx, err := l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer tx.Rollback()
				must(question.Open(l.ctx, tx, key, fmt.Sprintf("Repair %s at %s", owner, head), "Inspect failure"))
				must(tx.Commit())
			}
			open(id, a)
			l.exec("UPDATE pull_owners SET question_id=$1 WHERE run_id=$2", id, owner)
			apply := func(op string, seq int, stale bool) {
				t.Helper()
				out, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: op, Token: fmt.Sprint(op, seq), Input: ir.Value{Data: map[string]any{"seq": seq}}})
				must(err)
				if out.Superseded != stale {
					t.Fatal(op, out)
				}
			}
			submit := func(base int, text string) {
				t.Helper()
				ok, err := question.Submit(l.ctx, l.DB, id, question.Event{ID: text, Kind: "answer", Base: base, Version: 1, Text: text, Source: "local", Present: true, Author: "operator"})
				must(err)
				if !ok {
					t.Fatal(text)
				}
			}
			apply("FindAnswers", 0, false)
			apply("SendQuestion", 1, false)
			replacement := strings.HasPrefix(mode, "replacement")
			seq, base := 3, 0
			if replacement {
				submit(0, "changes")
				apply("AcceptAnswer", 3, false)
				seq, base = 5, 1
			}
			if mode != "replacement-late" {
				submit(base, "approve")
			}
			if mode == "same-head" {
				b = a
			}
			enqueue("second", b)
			if mode == "replacement-late" {
				submit(1, "approve")
			}
			withdrawn := mode == "first-pending"
			apply("AcceptAnswer", seq, withdrawn)
			if withdrawn {
				apply("Withdraw", seq+1, false)
			}
			var generation, wakes int
			var linked bool
			var stage, answer string
			must(l.DB.QueryRowContext(l.ctx, `SELECT generation,question_id IS NOT NULL,state->>'stage',state->>'answer',
 (SELECT count(*) FROM question_wakes WHERE run_id=$1)
 FROM pull_owners o JOIN questions q ON q.run_id=$1 WHERE o.run_id=$2`, id, owner).Scan(&generation, &linked, &stage, &answer, &wakes))
			lookup := func(key, head string) any {
				t.Helper()
				open(key, head)
				l.exec(`UPDATE questions SET state=jsonb_set(state,'{ask,launch}','true')||'{"launch":true}'::jsonb WHERE run_id=$1`, key)
				found, err := question.Execute(l.ctx, l.DB, key, ir.Call{Activity: "FindAnswers", Token: "lookup", Input: ir.Value{Data: map[string]any{"seq": 0}}})
				must(err)
				return found.Value.Data["prior"]
			}
			prior := lookup("current", b)
			if !linked {
				if prior != "" {
					t.Fatal("cross-head suggestion", prior)
				}
				enqueue("third", a)
				must(l.DB.QueryRowContext(l.ctx, "SELECT generation FROM pull_owners WHERE run_id=$1", owner).Scan(&generation))
				prior = lookup("return", a)
			}
			t.Logf("generation=%d linked=%t stage=%s answer=%q wakes=%d prior=%v", generation, linked, stage, answer, wakes, prior)
			if linked != (mode == "same-head") || generation != map[bool]int{true: 1, false: 3}[linked] || wakes != map[bool]int{true: 2, false: 1}[replacement] || prior != answer {
				t.Fatal(mode)
			}
			if withdrawn && (stage != "Withdrawn" || answer != "") || !withdrawn && (stage != "Answered" || answer != "approve") {
				t.Fatal(stage, answer)
			}
		})
	}
}
