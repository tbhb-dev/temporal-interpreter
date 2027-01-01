package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Private schema only. Capture the observed set in the same transaction,
// including when the first observation already has multiple IDs.
func addReviewNotices(l *lab) {
	l.exec(`CREATE TABLE review_notices(intent text, ids bigint[], PRIMARY KEY(intent,ids));
 CREATE FUNCTION capture_conflict() RETURNS trigger LANGUAGE plpgsql AS $$
 DECLARE observed bigint[];
 BEGIN
 observed:=ARRAY(SELECT DISTINCT x FROM unnest(NEW.evidence) x ORDER BY x);
 IF cardinality(observed)>1 THEN
 INSERT INTO review_notices VALUES(NEW.intent,observed) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NULL;
 END $$;
 CREATE TRIGGER evidence_change AFTER INSERT OR UPDATE ON publication
 FOR EACH ROW EXECUTE FUNCTION capture_conflict()`)
}

func TestReviewNotices(t *testing.T) {
	l := newLab(t)
	l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,evidence bigint[] NOT NULL DEFAULT '{}')")
	addReviewNotices(l)
	p := reviewPublisher{db: l.DB}
	merge := func(key string, values ...int64) {
		t.Helper()
		if _, err := p.mergeReceipts(l.ctx, key, values); err != nil {
			t.Fatal(err)
		}
	}
	check := func(key, ids, notices string) {
		t.Helper()
		var seen, list string
		err := l.DB.QueryRowContext(l.ctx, `SELECT evidence::text,coalesce((SELECT string_agg(ids::text,'/' ORDER BY cardinality(ids)) FROM review_notices WHERE intent=$1),'') FROM publication WHERE intent=$1`, key).Scan(&seen, &list)
		if err != nil || seen != ids || list != notices {
			t.Fatal(key, seen, list, err)
		}
	}
	merge("R8", 1)
	check("R8", "{1}", "")
	merge("R8", 2)
	merge("R8", 2, 1)
	check("R8", "{1,2}", "{1,2}")
	// Force the notice insert to fail after the publisher updates evidence.
	l.exec("ALTER TABLE review_notices ADD CONSTRAINT fixture_stop CHECK (cardinality(ids)<3)")
	if _, err := p.mergeReceipts(l.ctx, "R8", []int64{3}); err == nil || !strings.Contains(err.Error(), "fixture_stop") {
		t.Fatal(err)
	}
	check("R8", "{1,2}", "{1,2}")
	l.exec("ALTER TABLE review_notices DROP CONSTRAINT fixture_stop")
	merge("R8", 3)
	merge("R8", 3)
	check("R8", "{1,2,3}", "{1,2}/{1,2,3}")
	merge("R9", 2, 1)
	merge("R9", 1, 2)
	check("R9", "{1,2}", "{1,2}")
	// Both arrival orders should serialize the first transition to conflict.
	for i := range 8 {
		key := fmt.Sprintf("concurrent-%d", i)
		done := make(chan error, 2)
		start := make(chan struct{})
		for _, id := range []int64{1, 2} {
			go func() {
				<-start
				_, err := p.mergeReceipts(l.ctx, key, []int64{id})
				done <- err
			}()
		}
		close(start)
		for range 2 {
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		}
		check(key, "{1,2}", "{1,2}")
	}
}

// Model a client concatenating two pages with an overlapping boundary.
// SimHub itself supplies a complete list in creation order.
func TestReviewOverlap(t *testing.T) {
	for _, mode := range []string{"empty", "reserved", "distinct", "two-ids"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			const key = "R8.1/fixture/approved"
			match := simhub.Step{Op: "review", Number: 7, Actor: "fixture", SHA: campaignHead, Text: key, State: "approved", ID: 1}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}, match}})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "two-ids" {
				match.ID = 2
				if err := h.Apply(match); err != nil {
					t.Fatal(err)
				}
			}
			var reviews []simhub.Review
			forgeRead(t, h, "pulls/7/reviews", &reviews)
			page := append([]simhub.Review{reviews[0]}, reviews...)
			if mode == "distinct" {
				page = reviews
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" {
					http.Error(w, "unexpected write", 405)
					return
				}
				json.NewEncoder(w).Encode(page)
			}))
			defer srv.Close()
			l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,evidence bigint[] NOT NULL DEFAULT '{}')")
			addReviewNotices(l)
			if mode == "reserved" {
				l.exec("INSERT INTO publication(intent) VALUES($1)", key)
			}
			p := reviewPublisher{db: l.DB, url: srv.URL, retainIDs: true, reserve: true}
			for attempt := range 2 {
				result, err := p.publish(l.ctx, key)
				if err != nil {
					t.Fatal(err)
				}
				var evidence string
				var notices int
				if err := l.DB.QueryRowContext(l.ctx, "SELECT evidence::text,(SELECT count(*) FROM review_notices) FROM publication").Scan(&evidence, &notices); err != nil {
					t.Fatal(err)
				}
				phase := result.Value.Data["phase"]
				want, ids, n := "posted", "{1}", 0
				if mode == "empty" && attempt == 0 {
					want, ids = "conflict", "{1,1}"
				}
				if mode == "two-ids" {
					want, ids, n = "conflict", "{1,2}", 1
					if attempt == 0 {
						ids = "{1,1,2}"
					}
				}
				t.Logf("attempt=%d phase=%s evidence=%s notices=%d", attempt+1, phase, evidence, notices)
				if phase != want || evidence != ids || notices != n {
					t.Fatal(result, evidence, notices)
				}
			}
		})
	}
}

// A simulated operator sees one set. Which other notices does the same
// acknowledgement cover? No real notification or operator command.
func TestReviewNoticeAck(t *testing.T) {
	for _, order := range []string{"before", "older", "newest", "rebuilt"} {
		for _, policy := range []string{"intent", "exact", "subset"} {
			t.Run(order+"/"+policy, func(t *testing.T) {
				l := newLab(t)
				l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,evidence bigint[] NOT NULL DEFAULT '{}')")
				addReviewNotices(l)
				l.exec("ALTER TABLE review_notices ADD COLUMN acknowledged boolean NOT NULL DEFAULT false")
				p := reviewPublisher{db: l.DB}
				merge := func(ids ...int64) {
					t.Helper()
					if _, err := p.mergeReceipts(l.ctx, "R8", ids); err != nil {
						t.Fatal(err)
					}
				}
				pending := func() string {
					t.Helper()
					var list string
					if err := l.DB.QueryRowContext(l.ctx, `SELECT coalesce(string_agg(ids::text,'/' ORDER BY ids),'')
 FROM review_notices WHERE intent='R8' AND NOT acknowledged`).Scan(&list); err != nil {
						t.Fatal(err)
					}
					return list
				}
				read := func() string {
					t.Helper()
					var ids string
					if err := l.DB.QueryRowContext(l.ctx, "SELECT evidence::text FROM publication WHERE intent='R8'").Scan(&ids); err != nil {
						t.Fatal(err)
					}
					return ids
				}
				ack := func(seen string) int64 {
					t.Helper()
					guard := map[string]string{"intent": "true", "exact": "ids=$1::bigint[]", "subset": "ids <@ $1::bigint[]"}[policy]
					var args []any
					if policy != "intent" {
						args = append(args, seen)
					}
					result, err := l.DB.ExecContext(l.ctx, "UPDATE review_notices SET acknowledged=true WHERE intent='R8' AND NOT acknowledged AND "+guard, args...)
					if err != nil {
						t.Fatal(err)
					}
					n, err := result.RowsAffected()
					if err != nil {
						t.Fatal(err)
					}
					return n
				}
				merge(1, 2)
				seen := read()
				if order == "before" {
					if ack(seen) != 1 {
						t.Fatal("missing notice")
					}
				}
				if order == "rebuilt" {
					l.exec("DELETE FROM publication")
					merge(1, 3)
				} else {
					merge(3)
				}
				if order == "newest" || order == "rebuilt" {
					seen = read()
				}
				if order != "before" {
					ack(seen)
				}
				prior := pending()
				if order == "before" && prior != "{1,2,3}" {
					t.Fatal("missing new notice", prior)
				}
				repeat := ack(seen)
				if (repeat != 0) != (order == "before" && policy == "intent") {
					t.Fatal("repeat changed", repeat)
				}
				want := ""
				switch order {
				case "before", "older":
					if policy != "intent" {
						want = "{1,2,3}"
					}
				case "newest":
					if policy == "exact" {
						want = "{1,2}"
					}
				case "rebuilt":
					if policy != "intent" {
						want = "{1,2}"
					}
				}
				got := pending()
				t.Logf("seen=%s beforeReplay=%q replayChanged=%d pending=%q", seen, prior, repeat, got)
				if got != want {
					t.Fatal(got, want)
				}
			})
		}
	}
}
