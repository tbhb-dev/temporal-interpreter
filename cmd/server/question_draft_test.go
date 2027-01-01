package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// Keep the draft and its simulated presence unchanged across a refresh.
// A second tab edits the same Question before the draft is sent.
func TestQuestionDraft(t *testing.T) {
	if os.Getenv("STUDIO_CAPTURE") != "1" {
		t.Skip("set STUDIO_CAPTURE=1 with Node")
	}
	for _, mode := range []string{"unrefreshed", "refreshed", "pinned", "resend", "exact"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			openQuestion(t, l.ctx, l.server, id)
			signals := map[string]int{}
			l.temporal = offlineQuestions{l.temporal, signals}
			api := l.api()
			url := "http://127.0.0.1:8090/api/runs/" + id
			get := func() []byte {
				res := httptest.NewRecorder()
				api.ServeHTTP(res, httptest.NewRequestWithContext(l.ctx, "GET", url, nil))
				if res.Code != 200 {
					t.Fatal(res.Code)
				}
				return res.Body.Bytes()
			}
			apply := func(op string, seq int) {
				t.Helper()
				out, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: op, Token: fmt.Sprint(seq), Input: ir.Value{Data: map[string]any{"seq": seq}}})
				must(err)
				if out.Superseded {
					t.Fatal(op)
				}
			}
			apply("FindAnswers", 0)
			apply("SendQuestion", 1)
			answer := func(base int, text string) {
				ok, err := question.Submit(l.ctx, l.DB, id, question.Event{Kind: "answer", ID: fmt.Sprint(base), Author: "operator", Source: "local", Present: true, Version: 1, Base: base, Text: text})
				must(err)
				if !ok {
					t.Fatal(text)
				}
				apply("AcceptAnswer", 3+2*base)
			}
			answer(0, "undecided")
			visible := get()
			answer(1, "changes")
			if mode != "unrefreshed" {
				visible = get()
			}
			capture := func(snapshot []byte, key string) question.Event {
				t.Helper()
				cmd := exec.CommandContext(l.ctx, "node", "../../web/test/draft.mjs", key)
				cmd.Stdin = bytes.NewReader(snapshot)
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				raw, err := cmd.Output()
				if err != nil {
					t.Fatal(err, stderr.String())
				}
				var draft question.Event
				must(json.Unmarshal(raw, &draft))

				return draft
			}
			post := func(e question.Event) *httptest.ResponseRecorder {
				t.Helper()
				raw, err := json.Marshal(e)
				must(err)
				req := httptest.NewRequestWithContext(l.ctx, "POST", url+"/question", bytes.NewReader(raw))
				req.Header.Set("Content-Type", "application/json")
				res := httptest.NewRecorder()
				api.ServeHTTP(res, req)

				return res
			}
			key := "draft"
			if mode == "resend" || mode == "exact" {
				key = "lost-refresh"
			}
			draft := capture(visible, key)
			if draft.Version != 1 || !draft.Present || draft.Text != "approve" || draft.Base != map[bool]int{true: 1, false: 2}[mode == "unrefreshed"] {
				t.Fatal(draft)
			}
			if mode == "pinned" {
				draft.Base = 1
			}
			res := post(draft)
			want, status, version, wakes := "changes", 409, 2, 0
			if mode == "refreshed" || mode == "resend" || mode == "exact" {
				want, status, version, wakes = "approve", 200, 3, 1
				if res.Code == 200 {
					apply("AcceptAnswer", 7)
				}
			}
			if mode == "resend" || mode == "exact" {
				if res.Code != 200 {
					t.Fatal(res.Body.String())
				}
				if mode == "resend" {
					draft = capture(get(), "next")
					if draft.Base != 3 || draft.ID == key {
						t.Fatal(draft)
					}
				}
				res = post(draft)
				if mode == "resend" {
					version, wakes = 4, 2
					apply("AcceptAnswer", 9)
				} else if res.Body.String() != "{\"accepted\":false}\n" {
					t.Fatal(res.Body.String())
				}
			}
			var state struct{ Question question.Record }
			must(json.Unmarshal(get(), &state))
			q := state.Question
			t.Logf("base=%d HTTP=%d version=%d answer=%s signals=%d", draft.Base, res.Code, q.AnswerVersion, q.Answer, signals[id])
			if res.Code != status || signals[id] != wakes || q.AnswerVersion != version || q.Answer != want || q.Pending {
				t.Fatal(q, res.Body.String())
			}
		})
	}
}
