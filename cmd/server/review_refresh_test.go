package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Compare whole API responses while a panel seat changes independently
// of graph progress. An optional counter belongs to this schema only.
func TestReviewRefresh(t *testing.T) {
	for _, counter := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "counter"}[counter], func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			panel := seedSeatReview(l, must)
			if counter {
				countReviewChanges(l)
			}
			api := l.api()
			var baseline map[string]any
			var versions []int
			read := func(want string) {
				t.Helper()
				res := httptest.NewRecorder()
				req := httptest.NewRequestWithContext(l.ctx, "GET", "http://127.0.0.1:8090/api/runs/"+l.queue, nil)
				api.ServeHTTP(res, req)
				if res.Code != 200 {
					t.Fatal(res.Code, res.Body.String())
				}
				var view map[string]any
				must(json.Unmarshal(res.Body.Bytes(), &view))
				r := view["review"].(map[string]any)
				vote := ""
				if votes, ok := r["votes"].(map[string]any); ok {
					vote = votes["agy"].(map[string]any)["verdict"].(string)
				}
				v, ok := view["display_version"].(float64)
				if ok != counter || vote != want {
					t.Fatal(v, vote)
				}
				versions = append(versions, int(v))
				t.Logf("vote=%q status=%v seq=%v version=%v", vote, view["status"], r["seq"], v)
				delete(view, "display_version")
				delete(r, "votes")
				if baseline == nil {
					baseline = view
				} else if !reflect.DeepEqual(baseline, view) {
					t.Fatal("another field changed", view)
				}
			}
			read("")
			c := ir.Call{Activity: "PanelVote", ID: "agy", Input: panel.Snapshot()}
			run := func(context.Context, review.Record) (review.Reply, error) {
				read("pending")
				return review.Reply{Verdict: "approve"}, nil
			}
			for range 2 {
				out, err := review.Execute(l.ctx, l.DB, l.queue, c, run, nil)
				must(err)
				if out.Value.Data["verdict"] != "approve" {
					t.Fatal(out)
				}
				read("approve")
			}
			want := []int{0, 0, 0, 0}
			if counter {
				want = []int{0, 1, 2, 2}
			}
			if !reflect.DeepEqual(versions, want) {
				t.Fatal(versions)
			}
		})
	}
}

func countReviewChanges(l *lab) {
	l.exec(`ALTER TABLE runs ADD COLUMN display_version integer NOT NULL DEFAULT 0;
 CREATE FUNCTION bump_display() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN UPDATE runs SET display_version=display_version+1 WHERE id=NEW.run_id; RETURN NEW; END $$;
 CREATE TRIGGER display_change AFTER UPDATE OF state ON reviews FOR EACH ROW
 WHEN (NEW.state IS DISTINCT FROM OLD.state) EXECUTE FUNCTION bump_display()`)
}

// Hold the parent run after both independent seat reservations. The
// callbacks are outside SQL, so only settlement can contend on this lock.
func TestReviewRefreshLock(t *testing.T) {
	for _, mode := range []string{"existing", "parent", "local"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			panel := seedSeatReview(l, must)
			version := "0"
			switch mode {
			case "parent":
				countReviewChanges(l)
				version = "runs.display_version"
			case "local":
				l.exec(`ALTER TABLE reviews ADD COLUMN display_version integer NOT NULL DEFAULT 0;
 CREATE FUNCTION bump_local() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN NEW.display_version=OLD.display_version+1; RETURN NEW; END $$;
 CREATE TRIGGER display_change BEFORE UPDATE OF state ON reviews FOR EACH ROW
 WHEN (NEW.state IS DISTINCT FROM OLD.state) EXECUTE FUNCTION bump_local()`)
				version = "reviews.display_version"
			}
			ready := make(chan struct{}, 2)
			releases := []chan struct{}{make(chan struct{}), make(chan struct{})}
			results := make(chan error, 2)
			for i, seat := range []string{"agy", "claude"} {
				c := ir.Call{ID: seat, Activity: "PanelVote", Input: panel.Snapshot()}
				go func() {
					_, err := review.Execute(l.ctx, l.DB, l.queue, c, func(ctx context.Context, _ review.Record) (review.Reply, error) {
						ready <- struct{}{}
						select {
						case <-releases[i]:
							return review.Reply{Verdict: "approve"}, nil
						case <-ctx.Done():
							return review.Reply{}, ctx.Err()
						}
					}, nil)
					results <- err
				}()
			}
			for range 2 {
				select {
				case <-ready:
				case err := <-results:
					t.Fatal("reservation failed", err)
				case <-l.ctx.Done():
					t.Fatal(l.ctx.Err())
				}
			}
			gate, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer gate.Rollback()
			var owner int
			must(gate.QueryRowContext(l.ctx, "SELECT pg_backend_pid() FROM runs WHERE id=$1 FOR UPDATE", l.queue).Scan(&owner))
			check := func(vote string, want int) {
				t.Helper()
				var a, b string
				var n int
				must(gate.QueryRowContext(l.ctx, `SELECT state#>>'{votes,agy,verdict}',state#>>'{votes,claude,verdict}',`+version+`
 FROM reviews JOIN runs ON run_id=id WHERE id=$1`, l.queue).Scan(&a, &b, &n))
				t.Logf("seats=%s,%s counter=%d", a, b, n)
				if a != vote || b != vote || n != want {
					t.Fatal(mode)
				}
			}
			close(releases[0])
			if mode == "parent" {
				// Follow the wait chain from the run lock to the first seat and
				// from that seat's review lock to its sibling.
				for i := range 2 {
					for {
						var blocked int
						must(gate.QueryRowContext(l.ctx, `SELECT coalesce(max(pid),0) FROM pg_locks
 WHERE NOT granted AND $1=ANY(pg_blocking_pids(pid))`, owner).Scan(&blocked))
						if blocked != 0 {
							owner = blocked
							break
						}
						select {
						case err := <-results:
							t.Fatal("expected blocked seat", err)
						case <-time.After(10 * time.Millisecond):
						}
					}
					if i == 0 {
						close(releases[1])
					}
				}
				check("pending", 2)
			} else {
				close(releases[1])
				must(<-results)
				must(<-results)
				check("approve", map[bool]int{true: 4, false: 0}[mode == "local"])
			}
			must(gate.Commit())
			if mode == "parent" {
				must(<-results)
				must(<-results)
				gate, err = l.DB.BeginTx(l.ctx, nil)
				must(err)
				defer gate.Rollback()
				check("approve", 4)
			}
		})
	}
}
