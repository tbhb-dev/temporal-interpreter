package runtime

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/simllm"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

type reviewAttempt struct {
	launch string
	turn   int
	patch  string
}

func (a reviewAttempt) prompt() string {
	return fmt.Sprintf("%slaunch=%s turn=%d patch=%x\n%s%s", reviewStart, a.launch, a.turn, sha256.Sum256([]byte(a.patch)), a.patch, reviewEnd)
}

// A private listener belongs to one launch. ACP does not tell us which
// request produced a chunk, so quarantine the whole turn on a retry.
func (o *geminiObserver) acceptsReview(owner, current reviewAttempt, text string) bool {
	if owner != current {
		return false
	}
	reply, err := attributedReply(text, owner.launch)
	if err != nil || (reply.Verdict != "approve" && reply.Verdict != "changes") {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.requests == 1 && len(o.completed) == 1 && o.completed[0].hash == sha256.Sum256([]byte(current.prompt())) && o.completed[0].output == text
}

func TestAgyReviewReceipt(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" {
		t.Skip("requires sandboxed agy")
	}
	current := reviewAttempt{"run7", 2, "-old\n+new"}
	const changes = `{"verdict":"changes","note":"final"}`
	for _, test := range []struct{ name, fault, final string }{
		{"clean", "", earlyVerdict},
		{"eof", "truncate", changes},
		{"retry", "abort-stream", changes},
		{"identical-retry", "abort-stream", earlyVerdict},
		{"wrong-input", "", earlyVerdict},
	} {
		t.Run(test.name, func(t *testing.T) {
			prompt := current.prompt()
			if test.name == "wrong-input" {
				prompt = strings.Replace(prompt, "+new", "+old", 1)
			}
			replies := []simllm.Reply{{Text: test.final}}
			if test.fault != "" {
				replies = append([]simllm.Reply{{Text: earlyVerdict, Fault: test.fault}}, replies...)
			}
			// Let auxiliary calls return the same approval, even on early EOF.
			fake := providerServer(t, []simllm.Rule{
				{Model: reviewModel, Contains: reviewStart, Replies: replies},
				{RepeatLast: true, Replies: []simllm.Reply{{Text: earlyVerdict}}},
			})
			observer := &geminiObserver{next: fake, expected: current.prompt()}
			answer := runHarness(t, "agy", "acp", prompt, observer)
			calls := fake.Calls()
			checkAttempts(t, "agy", test.fault, calls, false)
			observer.mu.Lock()
			requests, complete := observer.requests, len(observer.completed)
			observer.mu.Unlock()
			accepted := observer.acceptsReview(current, current, answer)
			_, decodeErr := attributedReply(answer, current.launch)
			t.Logf("foreground=%d auxiliary=%d complete=%d decoded=%t accepted=%t", requests, len(calls)-requests, complete, decodeErr == nil, accepted)
			if len(calls) <= requests {
				t.Fatal("background control missing")
			}
			for _, call := range calls {
				if call.Rule == 2 && (call.Model == reviewModel || !call.Stream) {
					t.Fatal("unexpected auxiliary call", call)
				}
			}
			wantComplete := 1
			if test.fault == "truncate" {
				wantComplete = 0
			}
			if complete != wantComplete || accepted != (test.name == "clean") {
				t.Fatal("wrong receipt decision")
			}
			if test.fault == "abort-stream" {
				if requests != 2 || !strings.HasSuffix(answer, test.final) || !observer.confirmsTurn(prompt, test.final) {
					t.Fatal(requests, complete, answer)
				}
				if observer.acceptsReview(current, current, test.final) {
					t.Fatal("retry accepted even with isolated final bytes")
				}
			} else if requests != 1 || answer != earlyVerdict || decodeErr != nil {
				t.Fatal(requests, complete, answer)
			}
			if test.name == "clean" {
				for _, other := range []reviewAttempt{{"run8", 2, current.patch}, {"run7", 3, current.patch}, {"run7", 2, "-old\n+different"}} {
					if observer.acceptsReview(current, other, answer) || observer.acceptsReview(other, other, answer) {
						t.Fatal("stale receipt", other)
					}
				}
				if observer.acceptsReview(current, current, changes) {
					t.Fatal("substituted decision")
				}
			}
		})
	}
}

// Drive the real vote reservation and settlement transactions. Only the
// runner changes. The simulator has no access to the review database.
func TestReservedReviewReceipt(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" || os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires sandboxed agy and local PostgreSQL")
	}
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable&search_path=pg_temp")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE TEMP TABLE reviews(run_id text primary key,state jsonb,dirty bool,question_id text,updated timestamptz)"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"clean", "unchecked-eof", "checked-eof", "redelivery"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			r := turnFixture(t, "ReviewPatch")
			r.Factory.Rounds[0].Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(r.Factory.Latest().Patch)))
			raw, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = db.ExecContext(ctx, "INSERT INTO reviews(run_id,state) VALUES($1,$2)", mode, raw); err != nil {
				t.Fatal(err)
			}
			c := ir.Call{Token: "op-1", Activity: "ReviewPatch", Invocation: engine.Invocation{ID: "agy", Input: r.Snapshot()}}
			redeliver := func() string {
				result, err := review.Execute(ctx, db, mode, c, func(context.Context, review.Record) (review.Reply, error) {
					t.Fatal("unexpected second prompt")
					return review.Reply{}, nil
				}, nil)
				if err != nil {
					t.Fatal(err)
				}
				return result.Value.Data["verdict"].(string)
			}
			calls := 0
			result, err := review.Execute(ctx, db, mode, c, func(_ context.Context, reserved review.Record) (review.Reply, error) {
				calls++
				attempt := reviewAttempt{identity.Start("agy-acp").Run, reserved.Seq, reserved.Factory.Latest().Patch}
				if reserved.Factory.Latest().Digest != fmt.Sprintf("%x", sha256.Sum256([]byte(attempt.patch))) {
					t.Fatal("patch changed")
				}
				fault := ""
				if strings.HasSuffix(mode, "-eof") {
					fault = "truncate"
				}
				fake := providerServer(t, []simllm.Rule{
					{Model: reviewModel, Contains: reviewStart, Replies: []simllm.Reply{{Text: earlyVerdict, Fault: fault}}},
					{RepeatLast: true, Replies: []simllm.Reply{{Text: "aux"}}},
				})
				observer := &geminiObserver{next: fake, expected: attempt.prompt()}
				answer := runHarness(t, "agy", "acp", attempt.prompt(), observer)
				checkAttempts(t, "agy", fault, fake.Calls(), false)
				if answer != earlyVerdict {
					t.Fatal(answer)
				}
				if mode != "unchecked-eof" && !observer.acceptsReview(attempt, attempt, answer) {
					return review.Reply{}, errors.New("unconfirmed verdict")
				}
				if mode == "redelivery" && redeliver() != "unavailable" {
					t.Fatal("pending seat survived duplicate")
				}
				return attributedReply(answer, attempt.launch)
			}, nil)
			want := "approve"
			if mode == "checked-eof" || mode == "redelivery" {
				want = "unavailable"
			}
			if mode == "redelivery" {
				if err == nil || !strings.Contains(err.Error(), "seat already settled") {
					t.Fatal(err)
				}
			} else if err != nil || result.Value.Data["verdict"] != want {
				t.Fatal(result, err)
			}
			if saved := redeliver(); saved != want || calls != 1 {
				t.Fatal(saved, calls)
			}
			t.Logf("prompts=%d stored=%s originalError=%v", calls, want, err)
		})
	}
}
