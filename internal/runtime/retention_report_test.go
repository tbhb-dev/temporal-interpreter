package runtime

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Inventory is limited to the exact keys created by this fixture.
// A candidate needs a separate grace period and a new check before use.
const retentionReport = `
 WITH consumers AS (
   SELECT object_key, bool_or(closed IS NULL) AS live,
     max(closed + greatest(retention,replay,recovery)) AS until_tick
   FROM fixture_refs GROUP BY object_key
 )
 SELECT name, CASE
   WHEN held THEN 'hold'
   WHEN live THEN 'live'
   WHEN uploading THEN 'upload'
   WHEN until_tick > $1 THEN 'window'
   WHEN until_tick IS NOT NULL THEN 'candidate'
   WHEN abandoned IS NULL THEN 'unknown'
   WHEN abandoned+3 > $1 THEN 'grace'
   ELSE 'orphan'
 END
 FROM fixture_inventory LEFT JOIN consumers USING(object_key)
 ORDER BY name`

func TestRetentionReport(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal, PostgreSQL and RustFS")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	s, err := Open(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	defer s.NATS.Close()
	db, err := s.DB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TEMP TABLE fixture_inventory(object_key text PRIMARY KEY,name text UNIQUE,
 held boolean DEFAULT false,uploading boolean DEFAULT false,abandoned int);
 CREATE TEMP TABLE fixture_refs(chain text PRIMARY KEY,object_key text REFERENCES fixture_inventory,
 closed int,retention int,replay int,recovery int)`)
	prefix := fmt.Sprintf("retain%d", time.Now().UnixNano())
	objects := map[string]string{}
	for _, name := range []string{"shared", "orphan", "inflight", "unknown"} {
		body := prefix + "-" + name
		ref := review.EvidenceAddress("patch", body)
		opts := minio.PutObjectOptions{ContentType: ref.MediaType, DisableMultipart: true}
		opts.SetMatchETagExcept("*")
		if _, err := s.Objects.PutObject(ctx, bucket, ref.ID, strings.NewReader(body), int64(ref.Bytes), opts); err != nil {
			t.Fatal(err)
		}
		// Teardown owns only successful exclusive creates. The report has no object client.
		defer func() {
			if err := s.Objects.RemoveObject(t.Context(), bucket, ref.ID, minio.RemoveObjectOptions{}); err != nil {
				t.Error(err)
			}
		}()
		objects[name] = body
		exec("INSERT INTO fixture_inventory(object_key,name) VALUES($1,$2)", ref.ID, name)
	}
	exec("UPDATE fixture_inventory SET uploading=true WHERE name IN ('orphan','inflight')")
	report := func(tick int, shared, orphan string) {
		t.Helper()
		tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		rows, err := tx.QueryContext(ctx, retentionReport, tick)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var got []string
		for rows.Next() {
			var name, state string
			if err := rows.Scan(&name, &state); err != nil {
				t.Fatal(err)
			}
			got = append(got, name+"="+state)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		line := strings.Join(got, " ")
		t.Logf("tick=%d %s", tick, line)
		if line != "inflight=upload orphan="+orphan+" shared="+shared+" unknown=unknown" {
			t.Fatal("unexpected report")
		}
	}
	tc, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer tc.Close()
	ref := review.EvidenceAddress("patch", objects["shared"])
	// Record the reference before accepting a start. Each queue stays idle
	// until the scheduled close step, including the late consumer.
	start := func(name string, retention, replay, recovery int) client.WorkflowRun {
		t.Helper()
		id := prefix + name
		exec("INSERT INTO fixture_refs VALUES($1,$2,NULL,$3,$4,$5)", id, ref.ID, retention, replay, recovery)
		run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, retainedPatch, *ref)
		if err != nil {
			t.Fatal(err)
		}
		return run
	}
	finish := func(run client.WorkflowRun, tick int) {
		t.Helper()
		w := worker.New(tc, run.GetID(), worker.Options{})
		w.RegisterWorkflow(retainedPatch)
		w.RegisterActivityWithOptions(func(ctx context.Context, r review.EvidenceRef) (string, error) {
			_, err := s.readEvidence(ctx, "patch", &r)
			return r.Digest, err
		}, activity.RegisterOptions{Name: "CheckPatch"})
		if err := w.Start(); err != nil {
			t.Fatal(err)
		}
		defer w.Stop()
		first := run.GetRunID()
		var digest string
		if err := run.Get(ctx, &digest); err != nil || digest != ref.Digest || run.GetRunID() == first {
			t.Fatalf("rollover %s digest=%s err=%v", run.GetID(), digest, err)
		}
		exec("UPDATE fixture_refs SET closed=$1 WHERE chain=$2", tick, run.GetID())
	}
	a, b := start("a", 3, 14, 2), start("b", 4, 1, 1)
	report(0, "live", "upload")
	finish(a, 1)
	exec("UPDATE fixture_inventory SET uploading=false,abandoned=2 WHERE name='orphan'")
	report(4, "live", "grace")
	report(5, "live", "orphan")
	finish(b, 7)
	report(11, "window", "orphan")
	report(14, "window", "orphan")
	report(15, "candidate", "orphan")
	late := start("late", 1, 2, 7)
	report(16, "live", "orphan")
	finish(late, 17)
	report(23, "window", "orphan")
	exec("UPDATE fixture_inventory SET held=true WHERE name='shared'")
	report(24, "hold", "orphan")
	exec("UPDATE fixture_inventory SET held=false WHERE name='shared'")
	report(24, "candidate", "orphan")
	for _, body := range objects {
		got, err := s.readEvidence(ctx, "patch", review.EvidenceAddress("patch", body))
		if err != nil || got != body {
			t.Fatal("report changed object", err)
		}
	}
}
