package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

// Real interpreter and persistence, isolated host. Nothing registered here
// is callable from Studio or the regular worker's task queue.
type lab struct {
	*server
	t     *testing.T
	ctx   context.Context
	queue string
	ops   runtime.Operations
}

func newLab(t *testing.T) *lab {
	ctx, s, id := durabilityHost(t)
	return &lab{server: s, t: t, ctx: ctx, queue: id}
}

func (l *lab) exec(q string, args ...any) {
	l.t.Helper()
	if _, err := l.DB.ExecContext(l.ctx, q, args...); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) graph(file string, id string) runtime.RunV2 {
	l.t.Helper()
	run, rev, data := l.prepareGraph(file, id)
	l.exec("INSERT INTO runs(id,revision,input) VALUES($1,$2,$3)", id, rev, data)
	return run
}

func (l *lab) prepareGraph(file string, id string) (runtime.RunV2, string, []byte) {
	l.t.Helper()
	raw, err := os.ReadFile("testdata/" + file + ".json")
	if err != nil {
		l.t.Fatal(err)
	}
	if _, err = l.ops.Compile(raw); err != nil {
		l.t.Fatal(err)
	}
	rev, b, err := ir.Revision(raw)
	if err != nil {
		l.t.Fatal(err)
	}
	input := ir.Value{Tag: "Key", Data: map[string]any{"id": id}}
	data, err := json.Marshal(input)
	if err != nil {
		l.t.Fatal(err)
	}
	l.exec("INSERT INTO revisions(id,name,definition) VALUES($1,$2,$3)", rev, file, b)
	return runtime.RunV2{ID: id, Definition: raw, Input: input}, rev, data
}

func (l *lab) start(hooks ...interceptor.WorkerInterceptor) func() {
	w := worker.New(l.temporal, l.queue, worker.Options{Interceptors: hooks})
	w.RegisterWorkflowWithOptions(l.ops.InterpretV2, workflow.RegisterOptions{Name: "InterpretV2"})
	w.RegisterActivity(l.BeginV2)
	w.RegisterActivity(l.Record)
	w.RegisterActivityWithOptions(func(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
		return l.ops.Invoke(l.Store, ctx, id, c)
	}, activity.RegisterOptions{Name: "InvokeV2"})
	if err := w.Start(); err != nil {
		l.t.Fatal(err)
	}
	stop := sync.OnceFunc(w.Stop)
	l.t.Cleanup(stop)
	return stop
}

func (l *lab) signal(ctx context.Context, r runtime.RunV2) (client.WorkflowRun, error) {
	opts := client.StartWorkflowOptions{ID: r.ID, TaskQueue: l.queue, WorkflowExecutionTimeout: 90 * time.Second}
	return l.temporal.SignalWithStartWorkflow(ctx, r.ID, "wake", true, opts, "InterpretV2", r)
}

func (l *lab) wake(r runtime.RunV2) client.WorkflowRun {
	l.t.Helper()
	run, err := l.signal(l.ctx, r)
	if err != nil {
		l.t.Fatal(err)
	}
	return run
}

func (l *lab) finish(run client.WorkflowRun, want string) {
	l.t.Helper()
	var got ir.Value
	if err := run.Get(l.ctx, &got); err != nil || got.Data["phase"] != want {
		l.t.Fatalf("%s: expected %s, got %+v (%v)", run.GetID(), want, got, err)
	}
}

func (l *lab) register(name string, types ir.Types, input ir.Type, effect ir.Effect, fn runtime.Operation) {
	l.t.Helper()
	c := ir.Contract{Version: 1, Effect: effect, Types: types, Input: input, Output: "State", InfraAttempts: 2, TimeoutSeconds: 10}
	if err := l.ops.Register(name, c, fn); err != nil {
		l.t.Fatal(err)
	}
}
