package main

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

func TestReplacementAnswer(t *testing.T) {
	raw, err := os.ReadFile("../../examples/review.json")
	if err != nil {
		t.Fatal(err)
	}
	rev, b, err := ir.Revision(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, first, second, consumeAt, verdict string
		pending, eligible                       bool
	}{
		{"both-before", "approve", "changes", "after", "changes", true, false},
		{"between", "approve", "changes", "between", "approve", false, false},
		{"pending", "approve", "changes", "pending", "approve", false, false},
		{"same", "approve", "approve", "between", "approve", false, false},
		{"reverse", "changes", "approve", "between", "changes", false, false},
		{"clarify", "unclear", "approve", "between", "approve", true, true},
		{"rejected", "approve", "changes", "between", "approve", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			input := ir.Value{Tag: "Subject", Data: map[string]any{"subject": "fixture", "version": 1, "maker": "fixture"}}
			r, err := review.New(input, "fixture")
			if err != nil {
				t.Fatal(err)
			}
			encode := func(x any) []byte {
				data, err := json.Marshal(x)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			l.exec("INSERT INTO revisions(id,name,definition) VALUES($1,'Review',$2)", rev, b)
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, encode(input))
			l.exec("INSERT INTO reviews(run_id,state) VALUES($1,$2)", id, encode(r))
			qid := "operator-" + id
			step := 0
			exec := func(isReview bool, name string) {
				t.Helper()
				step++
				c := ir.Call{Activity: name, Token: fmt.Sprint(step)}
				query, target := "SELECT state->>'seq' FROM questions WHERE run_id=$1", qid
				if isReview {
					query, target = "SELECT state->>'seq' FROM reviews WHERE run_id=$1", id
				}
				var seq int
				if err := l.DB.QueryRowContext(l.ctx, query, target).Scan(&seq); err != nil {
					t.Fatal(err)
				}
				c.Input = ir.Value{Data: map[string]any{"seq": seq}}
				var result ir.Result
				var err error
				if isReview {
					result, err = review.Execute(l.ctx, l.DB, id, c, nil, nil)
				} else {
					result, err = question.Execute(l.ctx, l.DB, qid, c)
				}
				if err != nil || result.Superseded {
					t.Fatal(c, result, err)
				}
			}
			exec(true, "ChooseReviewer")
			exec(true, "AskOperator")
			exec(false, "FindAnswers")
			exec(false, "SendQuestion")
			answer := func(version int, text string, present bool) {
				e := question.Event{ID: fmt.Sprint(version), Kind: "answer", Version: 1, Base: version - 1, Text: text, Author: "operator", Source: "local", Present: present}
				if ok, err := question.Submit(l.ctx, l.DB, qid, e); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			answer(1, tc.first, true)
			exec(false, "AcceptAnswer")
			if tc.consumeAt == "between" {
				exec(true, "ReadReview")
			}
			answer(2, tc.second, tc.name != "rejected")
			if tc.consumeAt == "pending" {
				exec(true, "ReadReview")
				var exposed bool
				err = l.DB.QueryRowContext(l.ctx, `SELECT r.state->>'stage'='Finished' AND r.state->>'verdict'='approve'
 AND r.state->>'counted'='true' AND q.state->>'pending'='true'
 FROM reviews r JOIN questions q ON q.run_id=r.question_id WHERE r.run_id=$1`, id).Scan(&exposed)
				if err != nil || !exposed {
					t.Fatal(exposed, err)
				}
			}
			exec(false, "AcceptAnswer")
			var pending bool
			err = l.DB.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM ("+pendingRecords+") p WHERE run_id=$1)", id).Scan(&pending)
			if err != nil || pending != tc.pending {
				t.Fatal(pending, err)
			}
			// Force another read even if the dispatcher found no work.
			exec(true, "ReadReview")
			var verdict, latest string
			var consumed, maxSeq int
			var counted, eligible bool
			err = l.DB.QueryRowContext(l.ctx, `SELECT r.state->>'verdict',r.state->>'counted',q.state->>'answer',
 r.consumed,w.seq, r.state->>'verdict'='approve' AND r.state->>'counted'='true'
 AND NOT (q.state->>'pending')::boolean AND w.seq=r.consumed
 FROM reviews r JOIN questions q ON r.question_id=q.run_id
 JOIN LATERAL (SELECT max(seq) AS seq FROM question_wakes WHERE run_id=q.run_id) w ON true WHERE r.run_id=$1`, id).Scan(&verdict, &counted, &latest, &consumed, &maxSeq, &eligible)
			wantLatest := tc.second
			if tc.name == "rejected" {
				wantLatest = tc.first
			}
			if err != nil || verdict != tc.verdict || !counted || latest != wantLatest || eligible != tc.eligible || (consumed == maxSeq) != (tc.pending || tc.name == "rejected") {
				t.Fatal(verdict, latest, consumed, maxSeq, eligible, err)
			}
			t.Logf("pending=%t counted=%s latest=%s consumed=%d/%d eligible=%t", pending, verdict, latest, consumed, maxSeq, eligible)
		})
	}
}
