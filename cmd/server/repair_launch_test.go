package main

import (
	"sync"
	"testing"

	"github.com/tbhb-dev/simhub"
)

// A scripted launch is a durable row, never a provider call. Compare
// spending a claim as issued with requiring exactly the same reasons.
func TestRepairLaunch(t *testing.T) {
	const both = "job/31,review/41"
	for _, tc := range []struct {
		name, before, after, claimed, current string
	}{
		{"both", "", "", both, both},
		{"original-gone", "green", "", "review/41", "review/41"},
		{"added-gone", "dismiss", "", "job/31", "job/31"},
		{"none", "both", "", "", ""},
		{"head-moved", "push", "", "", ""},
		{"late-green", "", "green", both, "review/41"},
		{"late-dismissal", "", "dismiss", both, "job/31"},
		{"late-both", "", "both", both, ""},
		{"late-push", "", "push", both, ""},
		{"late-addition", "", "extra", both, both + ",review/42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newSimPull(t)
			defer p.close()
			p.captureInvalidations(t)
			exec := func(q string) {
				t.Helper()
				if _, err := p.s.DB.ExecContext(p.ctx, q); err != nil {
					t.Fatal(err)
				}
			}
			exec(`CREATE VIEW active_repair AS
 SELECT r.id, string_agg(i.observation_id,',' ORDER BY i.observation_id) AS reasons
 FROM pull_repairs r JOIN pull_owners o USING(run_id) JOIN pull_inbox i ON i.repair_id=r.id
 WHERE NOT o.closed AND r.generation=o.generation AND r.status='prepared'
 AND i.disposition IN ('startFix','attachEvidence')
 AND NOT EXISTS (SELECT FROM invalidated_reasons x WHERE x.seq=i.seq)
 GROUP BY r.id;
 CREATE TABLE fixture_claim(id text,reasons text,PRIMARY KEY(id,reasons));
 CREATE TABLE fixture_launch(policy text,id text,reasons text,PRIMARY KEY(policy,id))`)
			p.drive(simhub.Step{Op: "open", Number: 7, SHA: campaignHead})
			p.drive(simhub.Step{Op: "job", Number: 7, Run: 80, Attempt: 1, ID: 31, Name: "slugify", State: "failure"})
			p.wait("SELECT EXISTS(SELECT FROM pull_repairs WHERE status='prepared')")
			p.drive(simhub.Step{Op: "review", Number: 7, ID: 41, Actor: "fixture", State: "changes_requested"})
			p.wait("SELECT EXISTS(SELECT FROM pull_inbox WHERE observation_id='review/41' AND disposition='attachEvidence')")
			change := func(which string) {
				if which == "green" || which == "both" {
					p.drive(simhub.Step{Op: "job", Number: 7, Run: 80, Attempt: 2, ID: 32, Name: "slugify", State: "success"})
				}
				if which == "dismiss" || which == "both" {
					p.drive(simhub.Step{Op: "dismiss", Number: 7, ID: 41})
				}
				if which == "push" {
					p.drive(simhub.Step{Op: "push", Number: 7, SHA: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"})
				}
				if which == "extra" {
					p.drive(simhub.Step{Op: "review", Number: 7, ID: 42, Actor: "second", State: "changes_requested"})
				}
				p.wait("SELECT NOT EXISTS(SELECT FROM pull_inbox WHERE disposition IS NULL)")
			}
			change(tc.before)
			exec("INSERT INTO fixture_claim SELECT * FROM active_repair")
			change(tc.after)
			var pair sync.WaitGroup
			for range 2 {
				pair.Go(func() {
					_, err := p.s.DB.ExecContext(p.ctx, `INSERT INTO fixture_launch
 SELECT 'frozen',id,reasons FROM fixture_claim
 UNION ALL
 SELECT 'checked',id,reasons FROM fixture_claim JOIN active_repair USING(id,reasons)
 ON CONFLICT DO NOTHING`)
					if err != nil {
						t.Error(err)
					}
				})
			}
			pair.Wait()
			var claimed, current string
			var frozen, checked, repairs int
			err := p.s.DB.QueryRowContext(p.ctx, `SELECT
 coalesce((SELECT reasons FROM fixture_claim),''),
 coalesce((SELECT reasons FROM active_repair),''),
 (SELECT count(*) FROM fixture_launch WHERE policy='frozen'),
 (SELECT count(*) FROM fixture_launch WHERE policy='checked'),
 (SELECT count(*) FROM pull_repairs)`).Scan(&claimed, &current, &frozen, &checked, &repairs)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("claimed=%q active=%q frozen=%d checked=%d repairs=%d", claimed, current, frozen, checked, repairs)
			if repairs != 1 || claimed != tc.claimed || current != tc.current || frozen > 1 || checked > 1 ||
				(frozen == 1) != (tc.claimed != "") || (checked == 1) != (tc.claimed != "" && tc.claimed == tc.current) {
				t.Fatal("unexpected launch")
			}
			// Model a new decision only if the checked launch has not spent the repair.
			// Keep the original claim intact. A matching claim is still required.
			exec(`INSERT INTO fixture_claim
 SELECT * FROM active_repair a WHERE NOT EXISTS
 (SELECT FROM fixture_launch l WHERE l.id=a.id AND l.policy='checked')
 ON CONFLICT DO NOTHING;
 INSERT INTO fixture_launch
 SELECT 'checked',id,reasons FROM fixture_claim JOIN active_repair USING(id,reasons)
 ON CONFLICT DO NOTHING`)
			var count int
			var launched string
			if err := p.s.DB.QueryRowContext(p.ctx, `SELECT (SELECT count(*) FROM fixture_claim),
 coalesce((SELECT reasons FROM fixture_launch WHERE policy='checked'),'')`).Scan(&count, &launched); err != nil {
				t.Fatal(err)
			}
			expected := frozen
			if current != "" && checked == 0 {
				expected++
			}
			if launched != tc.current || count != expected {
				t.Fatalf("claims=%d launch=%q", count, launched)
			}
			t.Logf("after fresh decision claims=%d launch=%q", count, launched)
		})
	}
}
