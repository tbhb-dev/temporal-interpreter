package main

import (
	"database/sql"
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

// Start the acknowledgement before the third ID commits, but do not let
// it finish until afterwards. Retry with the same client command ID.
func TestReviewAckRace(t *testing.T) {
	for _, outcome := range []string{"commit", "rollback"} {
		for _, policy := range []string{"intent", "command", "observed"} {
			t.Run(outcome+"/"+policy, func(t *testing.T) {
				l := newLab(t)
				l.exec("CREATE TABLE publication(intent text PRIMARY KEY,receipt bigint NOT NULL DEFAULT 0,evidence bigint[] NOT NULL DEFAULT '{}')")
				addReviewNotices(l)
				l.exec("ALTER TABLE review_notices ADD COLUMN acknowledged boolean NOT NULL DEFAULT false; CREATE TABLE commands(id text PRIMARY KEY)")
				p := reviewPublisher{db: l.DB}
				if _, err := p.mergeReceipts(l.ctx, "R8", []int64{1, 2}); err != nil {
					t.Fatal(err)
				}
				begin := func() *sql.Tx {
					t.Helper()
					tx, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { tx.Rollback() })
					return tx
				}
				lock := begin()
				var pid int
				if err := lock.QueryRowContext(l.ctx, "SELECT pg_backend_pid() FROM review_notices WHERE intent='R8' FOR UPDATE").Scan(&pid); err != nil {
					t.Fatal(err)
				}
				q := "UPDATE review_notices SET acknowledged=true WHERE intent='R8' AND NOT acknowledged"
				switch policy {
				case "command":
					q = "WITH accepted AS (INSERT INTO commands VALUES ('ack-1') ON CONFLICT DO NOTHING RETURNING id) " + q + " AND EXISTS(SELECT FROM accepted)"
				case "observed":
					q += " AND ids='{1,2}'::bigint[]"
				}
				first := begin()
				done := make(chan error, 1)
				go func() {
					result, err := first.ExecContext(l.ctx, q)
					if err == nil {
						var n int64
						n, err = result.RowsAffected()
						if err == nil && n != 1 {
							err = fmt.Errorf("first update matched %d rows", n)
						}
					}
					done <- err
				}()
				waitForBlockedWriter(t, l.ctx, lock, pid)
				if _, err := p.mergeReceipts(l.ctx, "R8", []int64{3}); err != nil {
					t.Fatal(err)
				}
				if err := lock.Commit(); err != nil {
					t.Fatal(err)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				finish := first.Commit
				if outcome == "rollback" {
					finish = first.Rollback
				}
				if err := finish(); err != nil {
					t.Fatal(err)
				}
				pending := func() string {
					t.Helper()
					var sets string
					if err := l.DB.QueryRowContext(l.ctx, "SELECT coalesce(string_agg(ids::text,'/' ORDER BY ids),'') FROM review_notices WHERE NOT acknowledged").Scan(&sets); err != nil {
						t.Fatal(err)
					}
					return sets
				}
				before := pending()
				want := "{1,2,3}"
				if outcome == "rollback" {
					want = "{1,2}/" + want
				}
				if before != want {
					t.Fatal(before, want)
				}
				l.exec(q)
				after := pending()
				t.Logf("pending before retry=%q after=%q", before, after)
				want = ""
				if policy == "observed" || policy == "command" && outcome == "commit" {
					want = "{1,2,3}"
				}
				if after != want {
					t.Fatal(after, want)
				}
			})
		}
	}
}

// Contrast a sequence cursor with polling pending rows. The destination
// commits independently so a dispatcher's rollback cannot undo delivery.
func TestReviewNoticeDispatch(t *testing.T) {
	l := newLab(t)
	l.exec("CREATE TABLE publication(intent text PRIMARY KEY,evidence bigint[])")
	addReviewNotices(l)
	l.exec(`ALTER TABLE review_notices ADD ordinal bigserial UNIQUE, ADD sent boolean NOT NULL DEFAULT false;
 CREATE TABLE destination(intent text,ids bigint[],arrival bigserial);
 CREATE TABLE per_intent(intent text PRIMARY KEY,ids bigint[]);
 CREATE TABLE per_set(intent text,ids bigint[],PRIMARY KEY(intent,ids))`)
	begin := func() *sql.Tx {
		t.Helper()
		tx, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback() })
		return tx
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	first := begin()
	_, err := first.ExecContext(l.ctx, "INSERT INTO publication VALUES('R8','{1,2}')")
	check(err)
	l.exec("INSERT INTO publication VALUES('R9','{3,4}')")
	var cursor, later int
	check(l.DB.QueryRowContext(l.ctx, "SELECT ordinal FROM review_notices ORDER BY ordinal LIMIT 1").Scan(&cursor))
	check(first.Commit())
	check(l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM review_notices WHERE ordinal>$1", cursor).Scan(&later))
	if cursor != 2 || later != 0 {
		t.Fatal(cursor, later)
	}

	claim := func(tx *sql.Tx, want string) string {
		t.Helper()
		var got, ids string
		err := tx.QueryRowContext(l.ctx, `UPDATE review_notices SET sent=true WHERE ordinal=(
 SELECT ordinal FROM review_notices WHERE NOT sent ORDER BY ordinal LIMIT 1 FOR UPDATE SKIP LOCKED)
 RETURNING intent,ids::text`).Scan(&got, &ids)
		if want == "" && err == sql.ErrNoRows {
			return ""
		}
		if err != nil || got != want || want == "" {
			t.Fatal(got, want, err)
		}
		return ids
	}
	deliver := func(key, ids string) {
		// Each table models a separate destination policy.
		for _, table := range []string{"destination", "per_intent", "per_set"} {
			l.exec("INSERT INTO "+table+" VALUES($1,$2) ON CONFLICT DO NOTHING", key, ids)
		}
	}
	a, b := begin(), begin()
	claim(a, "R8")
	nine := claim(b, "R9")
	claim(b, "")
	deliver("R9", nine)
	check(b.Commit())
	check(a.Rollback()) // crash before delivery
	c := begin()
	old := claim(c, "R8")
	deliver("R8", old)
	check(c.Rollback()) // crash after delivery
	d := begin()
	retry := claim(d, "R8")
	l.exec("UPDATE publication SET evidence='{1,2,5}' WHERE intent='R8'")
	e := begin()
	expanded := claim(e, "R8")
	if old != "{1,2}" || retry != old || expanded != "{1,2,5}" {
		t.Fatal(old, retry, expanded)
	}
	deliver("R8", expanded)
	check(e.Commit())
	// The older delivery is still in flight while the larger set commits.
	deliver("R8", retry)
	check(d.Commit())
	var last string
	check(l.DB.QueryRowContext(l.ctx, "SELECT ids::text FROM destination WHERE intent='R8' ORDER BY arrival DESC LIMIT 1").Scan(&last))
	if last != old {
		t.Fatal(last)
	}
	f := begin()
	claim(f, "")
	check(f.Rollback())
	for table, want := range map[string]string{"destination": "{1,2}/{1,2}/{1,2,5}", "per_intent": "{1,2}", "per_set": "{1,2}/{1,2,5}"} {
		var got string
		check(l.DB.QueryRowContext(l.ctx, "SELECT string_agg(ids::text,'/' ORDER BY cardinality(ids)) FROM "+table+" WHERE intent='R8'").Scan(&got))
		t.Logf("cursor=%d later=%d %s R8=%s", cursor, later, table, got)
		if got != want || nine != "{3,4}" {
			t.Fatal(got, nine)
		}
	}
}
