package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Use the same extractor and source budget in both shapes. Only the host
// reads Git. Scoped scripts cannot fetch sources or invoke native tools.
func researchGraph(t *testing.T, batch bool) []byte {
	const extract = `def find(q):
    for line in q['excerpt'].split('\n'):
        if line.startswith(q['prefix']):
            return {'id':q['id'], 'quote':line, 'source':q['source']}
    return {'id':q['id'], 'quote':'', 'source':''}
`
	code := extract + "def run(tag, data):\n    return {'items':[find(q) for q in data['items']]}"
	node := `{"id":"read","kind":"script","input":"Questions","returns":"Findings","code":%s,"routes":[{"to":"plan"}]}`
	if batch {
		code = extract + "def run(tag, data):\n    return find(data)"
		node = `{"id":"read","kind":"foreach","input":"Questions","returns":"Findings","concurrency":2,
 "body":{"budget":2,"entry":{"to":"find"},"nodes":[
 {"id":"find","kind":"script","input":"Question","returns":"Finding","code":%s,"routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Finding"}]},"routes":[{"to":"plan"}]}`
	}
	encoded, err := json.Marshal(code)
	if err != nil {
		t.Fatal(err)
	}
	raw := fmt.Appendf(nil, `{"version":2,"name":"Research","input":"Questions","budget":4,"entry":{"to":"read"},
 "types":{
 "Questions":{"record":{"items":{"list":"Question"}}},
 "Question":{"record":{"id":"string","prefix":"string","excerpt":"string","source":"string"}},
 "Findings":{"record":{"items":{"list":"Finding"}}},
 "Finding":{"record":{"id":"string","quote":"string","source":"string"}}},
 "nodes":[%s,{"id":"plan","kind":"end","input":"Findings"}]}`, fmt.Sprintf(node, encoded))
	if _, err := ir.Compile(raw, ir.Registry{}); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestResearchBatch(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local Temporal")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	rev, err := gitText(ctx, "../..", "rev-parse", "HEAD")
	must(err)
	head := strings.TrimSpace(rev)
	readme, err := gitText(ctx, "../..", "show", head+":README.md")
	must(err)
	type source struct{ prefix, quote, link string }
	sources := map[string]source{}
	for id, prefix := range map[string]string{"stack": "docker compose up", "worker": ".bin/worker", "studio": "pnpm --dir web dev"} {
		lines := strings.Split(readme, "\n")
		i := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, prefix) })
		if i < 0 {
			t.Fatal("missing source", id)
		}
		sources[id] = source{prefix, lines[i], fmt.Sprintf("https://github.com/tbhb-dev/temporal-interpreter/blob/%s/README.md#L%d", head, i+1)}
	}
	tc, err := client.Dial(client.Options{})
	must(err)
	defer tc.Close()
	for _, batch := range []bool{false, true} {
		raw := researchGraph(t, batch)
		for _, mode := range []string{"clean", "duplicate", "missing", "push", "bad-link"} {
			t.Run(fmt.Sprintf("foreach=%t/%s", batch, mode), func(t *testing.T) {
				ids := []string{"stack", "worker", "studio"}
				if mode == "duplicate" {
					ids = append(ids, "worker")
				}
				seen := map[string]bool{}
				var items []any
				for _, id := range ids {
					if seen[id] {
						continue
					}
					seen[id] = true
					s := sources[id]
					excerpt := "Startup commands\n" + s.quote
					if id == "worker" {
						if mode == "missing" {
							excerpt = ""
						}
						if mode == "bad-link" {
							s.link = sources["stack"].link
						}
					}
					items = append(items, map[string]any{"id": id, "excerpt": excerpt, "prefix": s.prefix, "source": s.link})
				}
				key := fmt.Sprintf("research-%d", time.Now().UnixNano())
				w := worker.New(tc, key, worker.Options{})
				w.RegisterWorkflow(InterpretV2)
				w.RegisterWorkflow(Scoped)
				w.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
				w.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
				var calls atomic.Int32
				var current atomic.Value
				current.Store(head)
				w.RegisterActivityWithOptions(func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
					n := calls.Add(1)
					reply, err := (&Store{}).InvokeV2(ctx, id, c)
					if mode == "push" && n == 1 {
						current.Store("new-head")
					}
					return reply, err
				}, activity.RegisterOptions{Name: "InvokeV2"})
				if err := w.Start(); err != nil {
					t.Fatal(err)
				}
				defer w.Stop()
				r := RunV2{ID: key, Definition: raw, Input: ir.Value{Tag: "Questions", Data: map[string]any{"items": items}}}
				start := time.Now()
				run, err := tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: key, TaskQueue: key, WorkflowExecutionTimeout: 30 * time.Second}, InterpretV2, r)
				if err != nil {
					t.Fatal(err)
				}
				var got ir.Value
				if err := run.Get(ctx, &got); err != nil {
					t.Fatal(err)
				}
				elapsed := time.Since(start)
				plan := map[string]string{}
				for _, raw := range got.Data["items"].([]any) {
					f := raw.(map[string]any)
					id := f["id"].(string)
					src, ok := sources[id]
					if current.Load() == head && ok && f["quote"] == src.quote && f["source"] == src.link {
						plan[id] = src.quote
					}
				}
				want := 3
				if mode == "missing" || mode == "bad-link" {
					want = 2
					if plan["worker"] != "" {
						t.Fatal(plan)
					}
				}
				if mode == "push" {
					want = 0
				}
				wantCalls := int32(1)
				if batch {
					wantCalls = 3
				}
				if len(plan) != want || calls.Load() != wantCalls {
					t.Fatal(plan, calls.Load(), got)
				}
				t.Logf("coverage=%d/3 calls=%d elapsed=%v", len(plan), calls.Load(), elapsed)
			})
		}
	}
}
