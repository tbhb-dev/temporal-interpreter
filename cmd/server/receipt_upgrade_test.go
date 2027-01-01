package main

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// Both publishers share the additive schema. Only the new one knows the
// evidence column. Drive their publication functions directly in commit order.
func TestReceiptUpgrade(t *testing.T) {
	for _, mode := range []string{"default", "backfill-first", "backfill-after", "capture"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"}}})
			must(err)
			srv := httptest.NewServer(h)
			defer srv.Close()
			old := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true}
			current := &reviewPublisher{db: l.DB, url: old.url, reserve: true, retainIDs: true}
			l.exec("CREATE TABLE publication(intent text PRIMARY KEY, receipt bigint NOT NULL DEFAULT 0, decision text, consumed boolean NOT NULL DEFAULT false, evidence bigint[] NOT NULL DEFAULT '{}')")
			key := "demo/orbit/7/" + campaignHead + "/item8/plan1/R8.1/fixture/approved"
			publish := func(p *reviewPublisher) string {
				t.Helper()
				r, err := p.publish(l.ctx, key)
				must(err)
				return fmt.Sprint(r.Value.Data["phase"], "/", r.Value.Data["review"])
			}
			const backfill = "UPDATE publication SET evidence=ARRAY[receipt] WHERE receipt>0 AND cardinality(evidence)=0"
			if mode == "backfill-first" {
				l.exec(backfill)
			}
			if mode == "capture" {
				l.exec(`CREATE FUNCTION remember() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 NEW.evidence := ARRAY(SELECT DISTINCT x FROM unnest(NEW.evidence || NEW.receipt) x ORDER BY x);
 IF OLD.receipt>0 THEN NEW.receipt := OLD.receipt; END IF;
 RETURN NEW;
 END $$;
 CREATE TRIGGER remember BEFORE UPDATE ON publication FOR EACH ROW WHEN (NEW.receipt>0) EXECUTE FUNCTION remember()`)
			}
			if got := publish(old); got != "posted/1" {
				t.Fatal(got)
			}
			if mode == "backfill-after" {
				l.exec(backfill)
			}
			empty := publish(current)
			must(h.Apply(simhub.Step{Op: "sync"}))
			must(h.Apply(simhub.Step{Op: "review", Number: 7, ID: 2, Actor: "fixture", Text: key, State: "approved"}))
			must(h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}))
			active := publish(current)
			var observed string
			must(l.DB.QueryRowContext(l.ctx, "SELECT evidence::text FROM publication").Scan(&observed))
			legacy := publish(old)
			again := publish(current)
			var first int
			must(l.DB.QueryRowContext(l.ctx, "SELECT receipt FROM publication").Scan(&first))
			t.Logf("empty=%s active=%s evidence=%s legacy=%s again=%s stored=%d", empty, active, observed, legacy, again, first)
			seen := mode == "backfill-after" || mode == "capture"
			if seen {
				if empty != "posted/1" || active != "conflict/0" || observed != "{1,2}" || again != "conflict/0" {
					t.Fatal("lost historical receipt")
				}
			} else if empty != "unresolved/1" || active != "posted/1" || observed != "{2}" || again != "posted/2" {
				t.Fatal("expected incomplete history")
			}
			want := 2
			if mode == "capture" {
				want = 1
			}
			if first != want || legacy != "posted/2" || len(h.Snapshot().Truth.Reviews[7]) != 2 {
				t.Fatal(first, legacy)
			}
		})
	}
}
