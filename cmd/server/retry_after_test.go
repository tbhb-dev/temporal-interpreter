package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/failsafe-go/failsafe-go"
	"github.com/failsafe-go/failsafe-go/retrypolicy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
)

// Fixture budget: one future deadline up to a minute away. Round up to
// the graph's whole-second clock so a fractional second cannot leak.
func retryDeadline(now time.Time, values []string) int64 {
	if len(values) != 1 {
		return 0
	}
	raw := values[0]
	if seconds, err := strconv.ParseUint(raw, 10, 8); err == nil {
		if seconds == 0 || seconds > 60 {
			return 0
		}
		return now.Add(time.Duration(seconds)*time.Second + time.Second - time.Nanosecond).Unix()
	}
	date, err := http.ParseTime(raw)
	if err != nil || !date.After(now) || date.After(now.Add(time.Minute)) {
		return 0
	}
	return date.Unix()
}

func TestRetryDeadline(t *testing.T) {
	now := time.Unix(1900000000, 200000000).UTC()
	for _, tc := range []struct {
		values []string
		want   int64
	}{
		{nil, 0}, {[]string{"1", "2"}, 0}, {[]string{"0"}, 0}, {[]string{"-1"}, 0}, {[]string{"+1"}, 0}, {[]string{"1.5"}, 0},
		{[]string{"1"}, now.Unix() + 2}, {[]string{"60"}, now.Unix() + 61}, {[]string{"61"}, 0}, {[]string{"99999999999999999999999"}, 0},
		{[]string{now.Format(http.TimeFormat)}, 0}, {[]string{now.Add(9 * time.Second).Format(http.TimeFormat)}, now.Unix() + 9},
		{[]string{now.Add(2 * time.Minute).Format(http.TimeFormat)}, 0},
	} {
		if got := retryDeadline(now, tc.values); got != tc.want {
			t.Errorf("%q got %d want %d", tc.values, got, tc.want)
		}
	}
}

func TestRetryAfter(t *testing.T) {
	for _, tc := range []struct {
		name, hint, want           string
		attempts, requests, visits int
	}{
		{"restart", "4", "done", 2, 2, 2},
		{"early-wake", "6", "done", 3, 2, 3},
		{"cancel", "30", "canceled", 1, 1, 1},
		{"supersede", "30", "superseded", 2, 1, 2},
		{"malformed", "2s", "invalid", 1, 1, 1},
		{"again", "2", "exhausted", 2, 2, 2},
		{"transient", "2", "done", 2, 3, 2},
		{"lost-after", "4", "done", 3, 2, 2},
		{"lost-before", "30", "done", 2, 2, 1},
		{"pending", "30", "uncertain", 2, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			l.exec("CREATE TABLE retry_fixture(due bigint,current_head boolean,pending boolean DEFAULT false)")
			l.exec("INSERT INTO retry_fixture VALUES(0,true,false)")
			var requests, attempts atomic.Int32
			var firstDue atomic.Int64
			var early atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				if time.Now().Unix() < firstDue.Load() {
					early.Store(true)
				}
				if tc.name == "transient" {
					if n == 1 {
						w.WriteHeader(503)
						return
					}
					n--
				}
				if n == 1 || tc.name == "again" {
					w.Header().Set("Retry-After", tc.hint)
					w.WriteHeader(429)
					return
				}
				w.WriteHeader(200)
			}))
			t.Cleanup(srv.Close)
			types := ir.Types{"Key": {Record: ir.Fields{"id": "string"}}, "State": {Record: ir.Fields{"phase": "Phase", "due": "int"}}, "Phase": {Enum: []string{"deferred", "done", "invalid", "exhausted", "superseded", "uncertain"}}}
			transient := errors.New("fixture unavailable")
			policy := retrypolicy.NewBuilder[any]().HandleErrors(transient).WithMaxAttempts(2).WithDelay(10 * time.Millisecond).Build()
			l.register("ReadFixture", types, "Key", ir.ExternalEffect, func(_ *runtime.Store, ctx context.Context, _ string, _ ir.Call) (ir.Result, error) {
				attempt := attempts.Add(1)
				var due int64
				var current, pending bool
				if err := l.DB.QueryRowContext(ctx, "SELECT due,current_head,pending FROM retry_fixture").Scan(&due, &current, &pending); err != nil {
					return ir.Result{}, err
				}
				result := func(phase string) ir.Result {
					return ir.Result{Value: ir.Value{Tag: "State", Data: map[string]any{"phase": phase, "due": due}}}
				}
				if !current {
					return result("superseded"), nil
				}
				if time.Now().Unix() < due {
					return result("deferred"), nil
				}
				if pending {
					return result("uncertain"), nil
				}
				if tc.name == "pending" {
					if _, err := l.DB.ExecContext(ctx, "UPDATE retry_fixture SET pending=true"); err != nil {
						return ir.Result{}, err
					}
				}
				var status int
				var hints []string
				err := failsafe.With(policy).WithContext(ctx).Run(func() error {
					req, err := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
					if err != nil {
						return err
					}
					res, err := srv.Client().Do(req)
					if err != nil {
						return err
					}
					res.Body.Close()
					status = res.StatusCode
					hints = res.Header.Values("Retry-After")
					if status == 503 {
						return transient
					}
					return nil
				})
				if err != nil {
					return ir.Result{}, err
				}
				if status == 200 {
					return result("done"), nil
				}
				if status != 429 {
					return ir.Result{}, fmt.Errorf("unexpected status %d", status)
				}
				if due != 0 {
					return result("exhausted"), nil
				}
				due = retryDeadline(time.Now(), hints)
				if due == 0 {
					return result("invalid"), nil
				}
				firstDue.Store(due)
				if (tc.name == "lost-before" || tc.name == "pending") && attempt == 1 {
					return ir.Result{}, errors.New("lost before recording deadline")
				}
				if _, err := l.DB.ExecContext(ctx, "UPDATE retry_fixture SET due=$1,pending=false", due); err != nil {
					return ir.Result{}, err
				}
				if tc.name == "lost-after" && attempt == 1 {
					return ir.Result{}, errors.New("lost after recording deadline")
				}
				return result("deferred"), nil
			})
			g := l.graph("retry-after", l.queue)
			if tc.name == "early-wake" {
				g.PassLimit = 1
			}
			stop := l.start()
			run := l.wake(g)
			first := run.GetRunID()
			switch tc.name {
			case "restart", "early-wake", "cancel", "supersede":
				waitForTimer(t, l.ctx, l.temporal, g.ID, first, enum.EVENT_TYPE_TIMER_STARTED)
				switch tc.name {
				case "restart":
					stop()
					if time.Now().Unix() >= firstDue.Load() {
						t.Fatal("worker still running at deadline")
					}
					waitForTimer(t, l.ctx, l.temporal, g.ID, first, enum.EVENT_TYPE_TIMER_FIRED)
					l.start()
				case "cancel":
					if err := l.temporal.CancelWorkflow(l.ctx, g.ID, first); err != nil {
						t.Fatal(err)
					}
				default:
					if tc.name == "supersede" {
						l.exec("UPDATE retry_fixture SET current_head=false")
					}
					if err := l.temporal.SignalWorkflow(l.ctx, g.ID, first, "wake", true); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.name == "cancel" {
				if err := run.Get(l.ctx, nil); !temporal.IsCanceledError(err) {
					t.Fatal(err)
				}
			} else {
				l.finish(run, tc.want)
			}
			var visits, runs, deadlines int
			if err := l.DB.QueryRowContext(l.ctx, `SELECT count(*) FILTER(WHERE phase='running' AND payload#>>'{call,id}'='fetch'),count(DISTINCT payload->>'temporalRun'),
 count(DISTINCT payload#>>'{call,input,data,due}') FILTER(WHERE phase='sleeping') FROM events`).Scan(&visits, &runs, &deadlines); err != nil {
				t.Fatal(err)
			}
			t.Logf("attempts=%d requests=%d visits=%d runs=%d deadlines=%d early=%t outcome=%s", attempts.Load(), requests.Load(), visits, runs, deadlines, early.Load(), tc.want)
			if int(attempts.Load()) != tc.attempts || int(requests.Load()) != tc.requests || visits != tc.visits || early.Load() != (tc.name == "lost-before") || deadlines > 1 || (deadlines == 1) != (tc.name != "malformed" && tc.name != "lost-before" && tc.name != "pending") {
				t.Fatal("unexpected retry")
			}
			if tc.name == "early-wake" && (runs != 3 || deadlines != 1) {
				t.Fatal("deadline lost across rollover")
			}
		})
	}
}
