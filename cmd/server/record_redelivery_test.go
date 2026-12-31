package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
)

// Reapply the exact stored event directly, independently of whether
// a worker would normally deliver a stale attempt this late.
func TestRecordRedelivery(t *testing.T) {
	l := newLab(t)
	id := l.queue
	def := json.RawMessage(`{"version":2,"name":"Decide then release","types":{"Job":{"record":{"score":"int"}},"Decision":{"record":{"event":"string"}}},"input":"Job","entry":{"to":"approve"},"budget":3,"nodes":[
 {"id":"approve","kind":"approval","input":"Job","routes":[{"to":"gate"}]},
 {"id":"gate","kind":"select","input":"Job","returns":"Decision","signals":["release","hold"],"timeoutSeconds":60,"routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Decision"}]}`)
	rev, err := l.saveRaw(l.ctx, def)
	if err != nil {
		t.Fatal(err)
	}
	input := ir.Value{Tag: "Job", Data: map[string]any{"score": 7}}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, data)
	l.start()
	run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: 90 * time.Second}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
	if err != nil {
		t.Fatal(err)
	}
	api := l.api()
	url := "http://127.0.0.1:8090/api/runs/" + id
	post := func(action string, v any, want int) {
		t.Helper()
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(l.ctx, "POST", url+"/"+action, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatal(action, res.Code, res.Body.String())
		}
	}
	view := func(want string) []runtime.Event {
		t.Helper()
		res := httptest.NewRecorder()
		api.ServeHTTP(res, httptest.NewRequestWithContext(l.ctx, "GET", url, nil))
		var v struct {
			Status string
			Events []runtime.Event
		}
		if err := json.Unmarshal(res.Body.Bytes(), &v); err != nil || res.Code != 200 || v.Status != want || len(v.Events) == 0 {
			t.Fatal(res.Code, v.Status, err)
		}
		t.Logf("status=%s events=%d last=%s", v.Status, len(v.Events), v.Events[len(v.Events)-1].Phase)
		return v.Events
	}
	first := waitForPhase(t, l.ctx, l.server, id, "waiting", 0)
	initial := view("waiting")
	old := initial[len(initial)-1]
	post("decision", runtime.Decision{Step: first, Approved: true}, 200)
	second := waitForPhase(t, l.ctx, l.server, id, "selecting", first)
	current := view("selecting")
	latest := current[len(current)-1]
	decline := runtime.Decision{Step: first, Approved: false}
	release := runtime.Selection{Step: second, Event: "release"}
	post("decision", decline, 409)
	repeat := func(e runtime.Event, status string, prior []runtime.Event) {
		t.Helper()
		if err := l.Record(l.ctx, e); err != nil {
			t.Fatal(err)
		}
		if got := view(status); !reflect.DeepEqual(got, prior) {
			t.Fatal("event history changed")
		}
	}
	// Isolate the SQL projection. Only a new event may advance status.
	project := func(e runtime.Event, want int64) {
		t.Helper()
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		res, err := l.DB.ExecContext(l.ctx, `WITH added AS (
 INSERT INTO events(run_id,step,phase,payload) VALUES($1,$2,$3,$4)
 ON CONFLICT DO NOTHING RETURNING run_id,phase)
 UPDATE runs SET status=added.phase,detail=$5 FROM added
 WHERE runs.id=added.run_id AND status NOT IN ('completed','failed','canceled','rejected')`, e.Run, e.Call.Step, e.Phase, b, e.Detail)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := res.RowsAffected(); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	// Positive control on a separate run without a worker.
	control := old
	control.Run = id + "-control"
	l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", control.Run, rev, data)
	project(control, 1)
	project(control, 0)
	project(old, 0)
	if !reflect.DeepEqual(view("selecting"), current) {
		t.Fatal("projection changed the trace")
	}
	post("decision", decline, 409)
	repeat(old, "waiting", current)
	post("decision", decline, 200)
	post("selection", release, 409)
	// Suppressing duplicates also prevents repair by redelivery.
	project(latest, 0)
	view("waiting")
	repeat(latest, "selecting", current)
	post("selection", release, 200)
	var out ir.Value
	if err := run.Get(l.ctx, &out); err != nil || out.Data["event"] != "release" {
		t.Fatal(out, err)
	}
	terminal := view("completed")
	repeat(old, "completed", terminal)
	post("decision", decline, 409)
}
