package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

func TestLatePublisher(t *testing.T) {
	for _, mode := range []string{"overwrite", "skip", "reject", "reject-empty", "reject-same"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			must(err)
			srv := httptest.NewServer(h)
			defer srv.Close()
			current := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
			l.finish(startPublisher(l, current, true)(), "posted")
			var key string
			must(l.DB.QueryRowContext(l.ctx, "SELECT intent FROM publication").Scan(&key))
			if mode != "overwrite" {
				guardReviewReceipt(l, mode == "skip")
			}
			copyReview := func() {
				must(h.Apply(simhub.Step{Op: "review", Number: 7, ID: 2, Actor: "fixture", Text: key, State: "approved"}))
			}
			if mode != "reject-same" {
				must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
				if mode != "reject-empty" {
					copyReview()
				}
			}
			// Freeze the older publisher's exact GET across the newer reconciliation.
			captured, release := make(chan struct{}), make(chan struct{})
			slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					http.Error(w, "unexpected write", 405)
					return
				}
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, r)
				close(captured)
				select {
				case <-release:
					w.WriteHeader(rec.Code)
					w.Write(rec.Body.Bytes())
				case <-r.Context().Done():
				}
			}))
			defer slow.Close()
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			old := &reviewPublisher{db: l.DB, url: slow.URL + fixturePull + "/reviews", reserve: true}
			type outcome struct {
				id    int64
				phase string
				err   error
			}
			done := make(chan outcome, 1)
			go func() {
				r, err := old.publish(l.ctx, key)
				id, _ := r.Value.Data["review"].(int64)
				phase, _ := r.Value.Data["phase"].(string)
				done <- outcome{id, phase, err}
			}()
			select {
			case <-captured:
			case <-l.ctx.Done():
				t.Fatal(l.ctx.Err())
			}
			if mode == "reject-empty" || mode == "reject-same" {
				copyReview()
			}
			r, err := current.publish(l.ctx, key)
			must(err)
			if r.Value.Data["phase"] != "conflict" {
				t.Fatal(r)
			}
			close(release)
			got := <-done
			var scalar int
			var evidence string
			var accepted bool
			must(l.DB.QueryRowContext(l.ctx, `SELECT receipt,evidence::text,evidence=ARRAY[$1::bigint] FROM publication`, got.id).Scan(&scalar, &evidence, &accepted))
			t.Logf("old=%s/%d err=%v stored=%d evidence=%s accepted=%t", got.phase, got.id, got.err, scalar, evidence, accepted)
			want, stored := int64(2), 1
			switch mode {
			case "overwrite":
				stored = 2
			case "reject":
				var pg *pgconn.PgError
				if !errors.As(got.err, &pg) || pg.Code != "P0001" {
					t.Fatal(got.err)
				}
			case "reject-empty", "reject-same":
				want = 1
			}
			if mode != "reject" {
				must(got.err)
			}
			if got.phase != "posted" || got.id != want || scalar != stored || evidence != "{1,2}" || accepted {
				t.Fatal(got, scalar, evidence, accepted)
			}
		})
	}
}

func guardReviewReceipt(l *lab, skip bool) {
	action := "RAISE EXCEPTION 'conflicting receipt';"
	if skip {
		action = "RETURN NULL;"
	}
	l.exec(`CREATE FUNCTION guard_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN ` + action + ` END $$;
 CREATE TRIGGER guard BEFORE UPDATE ON publication FOR EACH ROW
 WHEN (cardinality(OLD.evidence)>1 AND NEW.receipt<>OLD.receipt) EXECUTE FUNCTION guard_receipt()`)
}

func TestReceiptRetry(t *testing.T) {
	for _, mode := range []string{"unchanged", "empty", "upgrade", "terminal"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			must(err)
			srv := httptest.NewServer(h)
			defer srv.Close()
			old := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true}
			current := &reviewPublisher{db: l.DB, url: old.url, reserve: true, retainIDs: true}
			var calls atomic.Int32
			start := startPublication(l, func(s *runtime.Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
				calls.Add(1)
				attempt := activity.GetInfo(ctx).Attempt
				if attempt > 1 && mode == "upgrade" {
					return current.invoke(s, ctx, id, c)
				}
				r, err := old.invoke(s, ctx, id, c)
				var pg *pgconn.PgError
				if attempt == 1 && errors.As(err, &pg) && pg.Code == "P0001" && mode != "unchanged" {
					if e := h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 2}); e != nil {
						return ir.Result{}, e
					}
					if mode == "terminal" {
						return ir.Result{}, temporal.NewNonRetryableApplicationError("conflicting receipt", "ReceiptConflict", err)
					}
				}
				return r, err
			}, true)
			key := "demo/orbit/7/" + campaignHead + "/item8/plan1/R8.1/fixture/approved"
			_, err = current.publish(l.ctx, key)
			must(err)
			must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
			must(h.Apply(simhub.Step{Op: "review", Number: 7, ID: 2, Actor: "fixture", Text: key, State: "approved"}))
			r, err := current.publish(l.ctx, key)
			must(err)
			if r.Value.Data["phase"] != "conflict" {
				t.Fatal(r)
			}
			guardReviewReceipt(l, false)
			var out ir.Value
			err = start().Get(l.ctx, &out)
			got := fmt.Sprint(out.Data["phase"], "/", out.Data["review"])
			if err != nil {
				if !strings.Contains(err.Error(), "conflicting receipt") {
					t.Fatal(err)
				}
				got = "failed"
			}
			var intact bool
			must(l.DB.QueryRowContext(l.ctx, "SELECT receipt=1 AND evidence='{1,2}' FROM publication").Scan(&intact))
			want := map[string]string{"unchanged": "failed", "empty": "posted/1", "upgrade": "conflict/0", "terminal": "failed"}[mode]
			n := int32(2)
			if mode == "terminal" {
				n = 1
			}
			reviews := h.Snapshot().Truth.Reviews[7]
			t.Logf("attempts=%d workflow=%s intact=%t", calls.Load(), got, intact)
			if calls.Load() != n || got != want || !intact || len(reviews) != 2 || (reviews[1].State == "DISMISSED") != (mode != "unchanged") {
				t.Fatal(calls.Load(), got, intact, reviews)
			}
		})
	}
}
