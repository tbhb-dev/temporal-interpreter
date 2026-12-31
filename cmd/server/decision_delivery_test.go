package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	enum "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
)

// Interleave a second HTTP request after the first SQL check.
type heldDecision struct {
	client.Client
	beforeSend func()
}

func (h heldDecision) SignalWorkflow(ctx context.Context, id, run, name string, arg any) error {
	h.beforeSend()
	return h.Client.SignalWorkflow(ctx, id, run, name, arg)
}

func TestDecisionDelivery(t *testing.T) {
	for _, tc := range []struct {
		name  string
		votes []bool
	}{
		{"approve-decline", []bool{true, false}},
		{"decline-approve", []bool{false, true}},
		{"double-approve", []bool{true, true}},
		{"held-decline", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			id := l.queue
			def := json.RawMessage(`{"version":2,"name":"Two gates","types":{"Key":{"record":{"id":"string"}}},"input":"Key","entry":{"to":"one"},"budget":3,"nodes":[
 {"id":"one","kind":"approval","input":"Key","routes":[{"to":"two"}]},
 {"id":"two","kind":"approval","input":"Key","routes":[{"to":"done"}]},
 {"id":"done","kind":"end","input":"Key"}]}`)
			rev, err := l.saveRaw(l.ctx, def)
			if err != nil {
				t.Fatal(err)
			}
			input := ir.Value{Tag: "Key", Data: map[string]any{"id": id}}
			data, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, data)
			stop := l.start()
			run, err := l.temporal.ExecuteWorkflow(l.ctx, client.StartWorkflowOptions{ID: id, TaskQueue: id, WorkflowExecutionTimeout: time.Minute}, "InterpretV2", runtime.RunV2{ID: id, Definition: def, Input: input})
			if err != nil {
				t.Fatal(err)
			}
			first := waitForPhase(t, l.ctx, l.server, id, "waiting", 0)
			stop()
			api := l.api()
			url := "http://127.0.0.1:8090/api/runs/" + id
			detail := func(want string) []byte {
				t.Helper()
				res := httptest.NewRecorder()
				api.ServeHTTP(res, httptest.NewRequestWithContext(l.ctx, "GET", url, nil))
				var view struct{ Status string }
				if err := json.Unmarshal(res.Body.Bytes(), &view); err != nil || res.Code != 200 || view.Status != want {
					t.Fatal(res.Code, view.Status, err)
				}
				return res.Body.Bytes()
			}
			var accepted []runtime.Decision
			post := func(step int, vote bool, code int) {
				t.Helper()
				d := runtime.Decision{Step: step, Approved: vote}
				b, err := json.Marshal(d)
				if err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequestWithContext(l.ctx, "POST", url+"/decision", bytes.NewReader(b))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				api.ServeHTTP(rec, req)
				if rec.Code != code {
					t.Fatal(d, rec.Code, rec.Body.String())
				}
				if code == 200 {
					var echo runtime.Decision
					if err := json.Unmarshal(rec.Body.Bytes(), &echo); err != nil || echo != d {
						t.Fatal(echo, err)
					}
					accepted = append(accepted, d)
				}
			}
			before := detail("waiting")
			post(first+1, true, 409)
			if tc.votes == nil {
				real := l.temporal
				l.temporal = heldDecision{real, func() {
					l.temporal = real
					post(first, true, 200)
					l.start()
					waitForPhase(t, l.ctx, l.server, id, "waiting", first)
				}}
				post(first, false, 200)
			} else {
				for _, vote := range tc.votes {
					post(first, vote, 200)
					if !bytes.Equal(before, detail("waiting")) {
						t.Fatal("run detail changed while worker stopped")
					}
				}
				l.start()

			}
			want := "rejected"
			if accepted[0].Approved {
				second := waitForPhase(t, l.ctx, l.server, id, "waiting", first)
				post(first, true, 409)
				post(second, true, 200)
				want = "completed"
			}
			var out ir.Value
			err = run.Get(l.ctx, &out)
			if want == "completed" {
				if err != nil || out.Data["id"] != id {
					t.Fatal(out, err)
				}
			} else if err == nil {
				t.Fatal("decline did not reject")
			}
			post(first, true, 409)
			detail(want)
			it := l.temporal.GetWorkflowHistory(l.ctx, id, run.GetRunID(), false, enum.HISTORY_EVENT_FILTER_TYPE_ALL_EVENT)
			var delivered []runtime.Decision
			for it.HasNext() {
				e, err := it.Next()
				if err != nil {
					t.Fatal(err)
				}
				if sig := e.GetWorkflowExecutionSignaledEventAttributes(); sig != nil {
					var d runtime.Decision
					if err := converter.GetDefaultDataConverter().FromPayloads(sig.Input, &d); err != nil || sig.SignalName != "decision" {
						t.Fatal(sig, err)
					}
					delivered = append(delivered, d)
				}
			}
			if !slices.Equal(accepted, delivered) {
				t.Fatal(accepted, delivered)
			}
			t.Logf("HTTP 200 and recorded signals=%v outcome=%s", delivered, want)
		})
	}
}
