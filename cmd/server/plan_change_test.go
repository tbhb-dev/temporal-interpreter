package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// One pull, one required job. A typed delivery carries a trusted plan version.
// A wake can only dirty the view. The source gate applies to both adapters.
func TestPlanChange(t *testing.T) {
	const head = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, mode := range []string{"typed", "wake", "typed-lost", "wake-lost"} {
		for _, order := range []string{"withdraw", "merge"} {
			t.Run(mode+"/"+order, func(t *testing.T) {
				l := newLab(t)
				h, err := simhub.Run(simhub.Scenario{Repo: "owner/repo", RepoID: 1, Installation: 1})
				if err != nil {
					t.Fatal(err)
				}
				apply := func(op string) {
					t.Helper()
					if err := h.Apply(simhub.Step{Op: op, Number: 1, SHA: head}); err != nil {
						t.Fatal(err)
					}
				}
				apply("open")
				l.exec(`CREATE TABLE source(plan int, green text);
					CREATE TABLE queue_entry(plan int);
					INSERT INTO queue_entry VALUES(7);
					CREATE TABLE at_merge(plan int, green text, approved bool);
					CREATE TABLE requests(id serial primary key, plan int unique, approved bool default false);
					CREATE TABLE audit(request int references requests);
					CREATE TABLE gaps(plan int primary key);
					CREATE TABLE defects(plan int, finding text, primary key(plan,finding));
					INSERT INTO requests(plan,approved) VALUES(7,true)`)
				l.exec("INSERT INTO source VALUES(7,$1)", head)
				scan := func(q string, dest ...any) {
					t.Helper()
					if err := l.DB.QueryRowContext(l.ctx, q).Scan(dest...); err != nil {
						t.Fatal(err)
					}
				}
				type view struct {
					plan            int
					green, approved bool
				}
				offline := errors.New("offline")
				down, reads := false, 0
				read := func() (view, error) {
					reads++
					if down {
						return view{}, offline
					}
					var v view
					err := l.DB.QueryRowContext(l.ctx, `SELECT s.plan,s.green=$1,coalesce(r.approved,false)
						FROM source s LEFT JOIN requests r USING(plan)`, head).Scan(&v.plan, &v.green, &v.approved)
					return v, err
				}
				held, err := read()
				if err != nil || !held.green || !held.approved {
					t.Fatal(held, err)
				}
				l.exec("UPDATE source SET plan=8")
				known, epoch := held.plan, 0
				lost := strings.HasSuffix(mode, "-lost")
				if !lost {
					for range 2 {
						if mode == "typed" {
							known = max(known, 8)
						} else {
							epoch++
						}
					}
				}
				// The held read started at epoch zero. A missed notification
				// bypasses both local fences, so revalidate at the destination.
				proposed := held.plan >= known && epoch == 0 && held.approved && held.green
				if proposed != lost {
					t.Fatal("unexpected stale proposal", proposed)
				}
				if proposed {
					var accepted bool
					err := l.DB.QueryRowContext(l.ctx, `SELECT EXISTS(SELECT 1 FROM source JOIN requests USING(plan)
						WHERE plan=$1 AND green=$2 AND approved)`, held.plan, head).Scan(&accepted)
					if err != nil || accepted {
						t.Fatal("stale authorization", accepted, err)
					}
				}
				down = true
				if _, err := read(); err != offline {
					t.Fatal(err)
				}
				// A rejected proposal also schedules reconciliation.
				// Both contenders consume the same queue entry. Capture the
				// evidence at consumption, before any later edit or verdict.
				withdraw := func() { l.exec("DELETE FROM queue_entry") }
				if order == "withdraw" {
					withdraw()
				}
				var consumed bool
				scan(`WITH popped AS (DELETE FROM queue_entry RETURNING plan),
					saved AS (INSERT INTO at_merge SELECT s.plan,s.green,coalesce(r.approved,false)
						FROM source s LEFT JOIN requests r USING(plan)
						WHERE EXISTS(SELECT FROM popped) RETURNING plan)
					SELECT EXISTS(SELECT FROM saved)`, &consumed)
				if consumed {
					apply("merge")
				}
				if order == "merge" {
					withdraw()
				}
				down = false
				current, err := read()
				if err != nil || current.approved || !current.green || current.plan != 8 {
					t.Fatal(current, err)
				}
				ensure := func(plan int) int {
					t.Helper()
					l.exec("INSERT INTO requests(plan) SELECT plan FROM source WHERE plan=$1 ON CONFLICT DO NOTHING", plan)
					var id int
					if err := l.DB.QueryRowContext(l.ctx, "SELECT id FROM requests WHERE plan=$1 AND NOT approved", plan).Scan(&id); err != nil {
						t.Fatal(err)
					}
					return id
				}
				id := ensure(current.plan)
				l.exec("INSERT INTO audit SELECT id FROM requests WHERE plan=$1", held.plan)
				// Fresh owner, no local request ID.
				resumed, err := read()
				if err != nil || resumed.approved || ensure(resumed.plan) != id {
					t.Fatal("wrong review after restart", resumed, err)
				}
				pr := h.Snapshot().Visible.Pulls[1]
				phase := "AwaitingReview"
				if pr.Merged {
					phase = "ReviewingMerged"
					// Looking at the current plan here would misattribute the gap.
					l.exec("UPDATE source SET plan=9")
					for range 2 {
						l.exec(`INSERT INTO gaps SELECT plan FROM at_merge
							WHERE green=$1 AND NOT approved ON CONFLICT DO NOTHING`, pr.Head.SHA)
						l.exec("INSERT INTO defects SELECT plan,'blocking' FROM gaps ON CONFLICT DO NOTHING")
					}
				}
				var requests, audit, gaps, defects int
				scan(`SELECT (SELECT count(*) FROM requests),(SELECT count(*) FROM audit JOIN requests ON request=id WHERE plan=7),
					(SELECT count(*) FROM gaps WHERE plan=8),(SELECT count(*) FROM defects)`, &requests, &audit, &gaps, &defects)
				want := 0
				if order == "merge" {
					want = 1
				}
				if consumed != pr.Merged || pr.Merged != (want == 1) || requests != 2 || audit != 1 || gaps != want || defects != want || reads != 4 {
					t.Fatalf("pull=%+v requests=%d audit=%d gaps=%d defects=%d reads=%d", pr, requests, audit, gaps, defects, reads)
				}
				t.Logf("stale proposal=%t reads=%d phase=%s defects=%d", proposed, reads, phase, defects)
			})
		}
	}
}
