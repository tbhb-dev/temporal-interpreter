package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// Both tabs saw base zero. Hold settlement until the second POST conflicts.
func TestAnswerConflict(t *testing.T) {
	for _, mode := range []string{"applied", "rejected", "rewrite", "withdrawn"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			openQuestion(t, l.ctx, l.server, id)
			signals := map[string]int{}
			l.temporal = offlineQuestions{l.temporal, signals}
			api := l.api()
			apply := func(name string, seq int) {
				t.Helper()
				result, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: name, Token: fmt.Sprint(seq), Input: ir.Value{Data: map[string]any{"seq": seq}}})
				if err != nil || result.Superseded {
					t.Fatal(name, err, result)
				}
			}
			post := func(e question.Event, status int, fresh bool) string {
				t.Helper()
				raw, err := json.Marshal(e)
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequestWithContext(l.ctx, "POST", "http://127.0.0.1:8090/api/runs/"+id+"/question", bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				api.ServeHTTP(res, req)
				if res.Code != status || status == 200 && res.Body.String() != fmt.Sprintf("{\"accepted\":%t}\n", fresh) {
					t.Fatal(e, res.Code, res.Body.String())
				}
				return res.Body.String()
			}
			apply("FindAnswers", 0)
			apply("SendQuestion", 1)
			a := question.Event{Kind: "answer", ID: "a", Author: "operator", Source: "local", Version: 1, Present: mode == "applied", Text: "changes"}
			b := a
			b.ID, b.Present, b.Text = "b", true, "approve"
			post(a, 200, true)
			conflict := post(b, 409, false)
			if mode == "withdrawn" {
				post(question.Event{Kind: "edit", ID: "edit"}, 200, true)
				apply("Withdraw", 4)
			} else {
				apply("AcceptAnswer", 3)
			}
			post(a, 200, false)
			a.Text = "corrected"
			post(a, 409, false)
			want, version, count := "changes", 1, 1
			switch mode {
			case "applied":
				if post(b, 409, false) != conflict {
					t.Fatal("pending and stale conflicts differ")
				}
			case "withdrawn":
				post(b, 409, false)
				want, version, count = "", 0, 2
			default:
				if mode == "rewrite" {
					b.Text = "abstain"
				}
				post(b, 200, true)
				apply("AcceptAnswer", 5)
				post(b, 200, false)
				want, count = b.Text, 2
			}
			var answer string
			var v, deliveries int
			var pending bool
			err := l.DB.QueryRowContext(l.ctx, `SELECT state->>'answer',(state->>'answerVersion')::int,(state->>'pending')::boolean,
   (SELECT count(*) FROM question_deliveries WHERE run_id=$1) FROM questions WHERE run_id=$1`, id).Scan(&answer, &v, &pending, &deliveries)
			t.Logf("answer=%q version=%d deliveries=%d signals=%d", answer, v, deliveries, signals[id])
			if err != nil || answer != want || v != version || pending || deliveries != count || signals[id] != count {
				t.Fatal(err, pending)
			}
		})
	}
}
