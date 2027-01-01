package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// A replacement lands on either side of a local dispatch check. The first
// outbound approval can arrive after the sender has already seen EOF.
func TestAnswerDispatch(t *testing.T) {
	for _, tc := range []struct {
		mode                 string
		attempted, committed int
	}{
		{"before-check", 0, 0}, {"after-send", 1, 1}, {"check-at-release", 1, 0},
		{"after-release-check", 1, 1}, {"pending", 1, 0}, {"rejected", 1, 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := l.queue
			openQuestion(t, l.ctx, l.server, id)
			apply := func(name string, seq int) {
				t.Helper()
				out, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: name, Token: fmt.Sprint(name, seq), Input: ir.Value{Data: map[string]any{"seq": seq}}})
				must(err)
				if out.Superseded {
					t.Fatal(name)
				}
			}
			submit := func(base int, text string, present bool) {
				t.Helper()
				ok, err := question.Submit(l.ctx, l.DB, id, question.Event{ID: text, Kind: "answer", Base: base, Version: 1, Author: "operator", Text: text, Source: "local", Present: present})
				must(err)
				if !ok {
					t.Fatal("duplicate answer")
				}
			}
			apply("FindAnswers", 0)
			apply("SendQuestion", 1)
			submit(0, "approve", true)
			apply("AcceptAnswer", 3)
			l.exec(`CREATE TABLE permit AS SELECT run_id,state->>'answerVersion' AS version
 FROM questions WHERE state->>'answer'='approve' AND NOT (state->>'pending')::boolean`)
			eligible := func() bool {
				var ok bool
				must(l.DB.QueryRowContext(l.ctx, `SELECT version=state->>'answerVersion' AND NOT (state->>'pending')::boolean
 FROM permit JOIN questions USING(run_id) WHERE run_id=$1`, id).Scan(&ok))
				return ok
			}
			replace := func() {
				submit(1, "changes", tc.mode != "rejected")
				if tc.mode != "pending" {
					apply("AcceptAnswer", 5)
				}
			}
			hub, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "feature", SHA: campaignHead}}})
			must(err)
			d := &reviewDestination{hub: hub, keyed: true, fault: "late"}
			srv := httptest.NewServer(d)
			defer srv.Close()
			if tc.mode == "before-check" {
				replace()
			}
			if eligible() {
				raw := []byte(fmt.Sprintf(`{"event":"APPROVE","commit_id":%q,"body":"R8/answer/1"}`, campaignHead))
				resp, err := srv.Client().Post(srv.URL+fixturePull+"/reviews", "application/json", bytes.NewReader(raw))
				if resp != nil {
					resp.Body.Close()
				}
				if err == nil || !errors.Is(err, io.EOF) {
					t.Fatal(err)
				}
				d.mu.Lock()
				defer d.mu.Unlock()
				if !bytes.Equal(raw, d.delayed) || len(hub.Snapshot().Truth.Reviews[7]) != 0 {
					t.Fatal("missing delayed request")
				}
				if tc.mode != "after-release-check" {
					replace()
				}
				release := tc.mode == "after-send" || eligible()
				if tc.mode == "after-release-check" {
					replace()
				}
				if release {
					w := httptest.NewRecorder()
					d.commit(w, fixturePull+"/reviews", d.delayed)
					if w.Code != 201 {
						t.Fatal(w.Code, w.Body.String())
					}
				}
			}
			reviews := hub.Snapshot().Truth.Reviews[7]
			current := eligible()
			t.Logf("attempts=%d approvals=%d current=%t", d.attempts, len(reviews), current)
			if current != (tc.mode == "rejected") || d.attempts != tc.attempted || len(reviews) != tc.committed || len(reviews) > 0 && reviews[0].State != "APPROVED" {
				t.Fatal(reviews)
			}
		})
	}
}
