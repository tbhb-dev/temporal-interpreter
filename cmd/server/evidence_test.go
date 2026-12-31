package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	historypb "go.temporal.io/api/history/v1"
	"go.temporal.io/sdk/worker"
	"google.golang.org/protobuf/proto"
)

func TestFactoryEvidenceHistory(t *testing.T) {
	ctx, s, key := durabilityHost(t)
	fixtureRepo(t, ctx)
	w := worker.New(s.temporal, key, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(s.BeginV2)
	w.RegisterActivity(s.Record)
	w.RegisterActivity(s.InvokeV2)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	s.temporal = crashClient{s.temporal, key, ""}
	raw, err := os.ReadFile("../../examples/factory.json")
	if err != nil {
		t.Fatal(err)
	}
	var g ir.Graph
	if err = ir.Decode(raw, &g); err != nil {
		t.Fatal(err)
	}
	var size [2]int
	for i, mode := range []string{"inline", "references"} {
		fields := g.Types["FactoryState"].Record
		if i == 0 {
			fields["patch"], fields["tests"] = "string", "string"
		} else {
			fields["patch"], fields["tests"] = "optional:artifact:string", "optional:artifact:string"
		}
		graph, err := json.Marshal(g)
		if err != nil {
			t.Fatal(err)
		}
		revision, err := s.saveRaw(ctx, graph)
		if err != nil {
			t.Fatal(err)
		}
		id := key + mode
		if err = s.startV2(ctx, id, revision, graph, ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "fixture"); err != nil {
			t.Fatal(err)
		}
		run := s.temporal.GetWorkflow(ctx, id, "")
		var value ir.Value
		if err = run.Get(ctx, &value); err != nil {
			t.Fatal(err)
		}
		if value.Data["ready"] != true || value.Data["round"] != float64(2) {
			t.Fatal(value)
		}
		var h historypb.History
		it := s.temporal.GetWorkflowHistory(ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
		for it.HasNext() {
			e, err := it.Next()
			if err != nil {
				t.Fatal(err)
			}
			h.Events = append(h.Events, e)
			size[i] += proto.Size(e)
		}
		data, err := proto.Marshal(&h)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte("diff --git")) != (i == 0) || bytes.Contains(data, []byte("PASS 10 slugify checks")) != (i == 0) {
			t.Fatal("unexpected evidence in history", mode)
		}
		// Count logical rows with patch bodies. PostgreSQL may compress
		// physical pages, and event objects mirror the JSON event payload.
		var rounds, effects, events int
		err = s.DB.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM reviews, jsonb_array_elements(state->'factory'->'rounds') r
  WHERE run_id=$1 AND r->>'patch' LIKE 'diff --git%'),
 (SELECT count(*) FROM review_effects WHERE run_id=$1 AND result::text LIKE '%diff --git%'),
 (SELECT count(*) FROM events WHERE run_id=$1 AND payload::text LIKE '%diff --git%')`, id).Scan(&rounds, &effects, &events)
		if err != nil || rounds != 2 || (effects > 0) != (i == 0) || (events > 0) != (i == 0) {
			t.Fatal("unexpected retained evidence", mode, rounds, effects, events, err)
		}
		t.Logf("%s patch bodies in rounds=%d effect rows=%d event rows=%d", mode, rounds, effects, events)
		if i == 1 {
			ref, ok := value.Data["patch"].(map[string]any)
			if !ok || ref["digest"] != value.Data["digest"] || ref["schema"] != "factory.patch.v1" {
				t.Fatal(ref)
			}
		}
		replay := worker.NewWorkflowReplayer()
		replay.RegisterWorkflow(runtime.InterpretV2)
		started := time.Now()
		if err = replay.ReplayWorkflowHistory(nil, &h); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s events=%d bytes=%d replay=%s", mode, len(h.Events), size[i], time.Since(started))
	}
	if size[1] >= size[0] {
		t.Fatal("expected reduced fixture history", size)
	}
}

func fixtureRepo(t *testing.T, ctx context.Context) {
	t.Helper()
	repo := t.TempDir()
	t.Setenv("TEST_REPO", repo)
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit", "--no-gpg-sign", "--allow-empty", "-m", "base"}} {
		if out, err := exec.CommandContext(ctx, "git", append([]string{"-C", repo, "-c", "core.hooksPath=/dev/null"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
}
