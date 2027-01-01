package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

func TestReminderDelivery(t *testing.T) {
	for _, mode := range []string{"before", "after", "before-replay", "after-replay"} {
		t.Run(mode, func(t *testing.T) {
			before := strings.HasPrefix(mode, "before")
			replay := strings.HasSuffix(mode, "replay")
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			r := openQuestion(t, l.ctx, l.server, l.queue)
			now := time.Now().Unix()
			l.exec(`UPDATE questions SET state=state || jsonb_build_object('stage','Open','sent',$2::bigint,'due',$3::bigint) WHERE run_id=$1`, l.queue, now, now+5)
			entered, release := make(chan struct{}), make(chan struct{})
			var attempts, stale atomic.Int32
			invoke := func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				first := c.Activity == "Remind" && attempts.Add(1) == 1
				pause := func() {
					close(entered)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				if first && before {
					pause()
				}
				out, err := question.Execute(ctx, l.DB, id, c)
				if c.Activity == "Remind" && out.Superseded {
					stale.Add(1)
				}
				if first && err == nil {
					if !before {
						pause()
					}
					return ir.Result{}, errors.New("fixture lost reminder reply")
				}
				return out, err
			}
			w := worker.New(l.temporal, l.queue, worker.Options{})
			w.RegisterWorkflow(runtime.InterpretV2)
			w.RegisterActivity(l.BeginV2)
			w.RegisterActivity(l.Record)
			w.RegisterActivityWithOptions(invoke, activity.RegisterOptions{Name: "InvokeV2"})
			must(w.Start())
			defer w.Stop()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			run := l.wake(r)
			select {
			case <-entered:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			waitForTimer(t, l.ctx, l.temporal, l.queue, run.GetRunID(), enum.EVENT_TYPE_TIMER_FIRED)
			reply := question.Event{Kind: "answer", ID: "reply", Version: 1, Text: "approve", Author: "operator", Source: "local", Present: true}
			ok, err := question.Submit(l.ctx, l.DB, l.queue, reply)
			must(err)
			if !ok {
				t.Fatal("answer refused")
			}
			dispatcher := server{Store: l.Store, temporal: wakeClient{l.temporal, l.queue}}
			if replay {
				raw, err := json.Marshal(reply)
				must(err)
				req := httptest.NewRequestWithContext(l.ctx, "POST", "/api/runs/"+l.queue+"/question", bytes.NewReader(raw))
				req.SetPathValue("id", l.queue)
				resp := httptest.NewRecorder()
				dispatcher.questionEvent(resp, req)
				if resp.Code != 200 || strings.TrimSpace(resp.Body.String()) != `{"accepted":false}` {
					t.Fatal(resp.Code, resp.Body.String())
				}
			} else {
				must(dispatcher.wake(l.ctx, l.queue))
			}
			close(release)
			if replay && !before {
				// The first sleep preceded the reminder. Wait for a second timer
				// before invoking the same pending-record path as the periodic sweep.
				for {
					it := l.temporal.GetWorkflowHistory(l.ctx, l.queue, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
					starts, signals := 0, 0
					for it.HasNext() {
						e, err := it.Next()
						must(err)
						switch e.EventType {
						case enum.EVENT_TYPE_TIMER_STARTED:
							starts++
						case enum.EVENT_TYPE_WORKFLOW_EXECUTION_SIGNALED:
							signals++
						}
					}
					if signals != 1 {
						t.Fatal("unexpected signal beyond startup", signals)
					}
					if starts == 2 {
						break
					}
					select {
					case <-time.After(100 * time.Millisecond):
					case <-l.ctx.Done():
						t.Fatal(l.ctx.Err())
					}
				}
				var dirty, pending bool
				must(l.DB.QueryRowContext(l.ctx, "SELECT dirty,state->>'pending' FROM questions WHERE run_id=$1", l.queue).Scan(&dirty, &pending))
				if !dirty || !pending {
					t.Fatal(dirty, pending)
				}
				must(dispatcher.wake(l.ctx, l.queue))
			}
			var result ir.Value
			must(run.Get(l.ctx, &result))
			var reminders, sleeps, wakes int
			var answer string
			must(l.DB.QueryRowContext(l.ctx, `SELECT state->>'reminders',state->>'answer',
 (SELECT count(*) FROM events WHERE run_id=$1 AND phase='sleeping'),
 (SELECT count(*) FROM question_wakes WHERE run_id=$1) FROM questions WHERE run_id=$1`, l.queue).Scan(&reminders, &answer, &sleeps, &wakes))
			t.Logf("attempts=%d superseded=%d reminders=%d sleeps=%d wakes=%d answer=%s", attempts.Load(), stale.Load(), reminders, sleeps, wakes, answer)
			if attempts.Load() != 2 || reminders != map[bool]int{true: 0, false: 1}[before] || stale.Load() != map[bool]int32{true: 2, false: 0}[before] || sleeps != 1+reminders || wakes != 1 || answer != "approve" || result.Data["stage"] != "Answered" {
				t.Fatal(result)
			}
		})
	}
}
