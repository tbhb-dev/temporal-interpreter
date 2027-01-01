package ows

import (
	"fmt"
	"testing"
	"time"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

func localClient(t *testing.T) (client.Client, string) {
	c, err := client.Dial(client.Options{HostPort: "127.0.0.1:7233"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, fmt.Sprintf("ows-%d", time.Now().UnixNano())
}

func liveRunner(t *testing.T) func(request) result {
	c, key := localClient(t)
	w := worker.New(c, key, worker.Options{})
	w.RegisterWorkflow(interpret)
	w.RegisterActivity(service)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Stop)
	serial := 0
	return func(in request) result {
		serial++
		r, err := c.ExecuteWorkflow(t.Context(), client.StartWorkflowOptions{ID: fmt.Sprintf("%s-%d", key, serial), TaskQueue: key, WorkflowExecutionTimeout: 20 * time.Second}, interpret, in)
		if err != nil {
			t.Fatal(err)
		}
		var got result
		if err := r.Get(t.Context(), &got); err != nil {
			t.Fatal(err)
		}
		replayRun(t, c, r.GetID(), r.GetRunID(), &got)
		return got
	}
}
