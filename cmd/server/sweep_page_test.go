package main

import (
	"context"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Acknowledge Question signals but never mark their rows clean.
// Initial starts still run on a real private Temporal queue.
type offlineQuestions struct {
	client.Client
	signals map[string]int
}

func (q offlineQuestions) SignalWithStartWorkflow(_ context.Context, id, _ string, _ any, _ client.StartWorkflowOptions, _ any, _ ...any) (client.WorkflowRun, error) {
	q.signals[id]++
	return nil, nil
}

func TestSweepPage(t *testing.T) {
	l := newLab(t)
	openQuestion(t, l.ctx, l.server, "q0")
	l.exec("INSERT INTO runs(id,revision,input) SELECT 'q'||n,revision,input FROM runs CROSS JOIN generate_series(1,99) n WHERE id='q0'")
	l.exec("INSERT INTO questions(run_id,state) SELECT 'q'||n,state FROM questions CROSS JOIN generate_series(1,99) n WHERE run_id='q0'")
	l.exec("UPDATE questions SET updated='2000-01-01'")
	rev, err := l.saveRaw(l.ctx, []byte(oneStep))
	if err != nil {
		t.Fatal(err)
	}
	l.exec(`INSERT INTO runs(id,revision,input,start_pending) VALUES($1,$2,'{"tag":"Empty","data":{}}',true)`, l.queue, rev)
	w := worker.New(l.temporal, l.queue, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(l.Record)
	w.RegisterActivity(l.BeginV2)
	if err := w.Start(); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	q := offlineQuestions{crashClient{l.temporal, l.queue, ""}, map[string]int{}}
	l.temporal = q
	type entry struct {
		id      string
		updated time.Time
	}
	const base = "SELECT run_id,updated FROM (" + pendingRecords + ") pending "
	// The extra timestamp column exposes the cursor without changing
	// the existing order or page size.
	page := func(query string, args ...any) []entry {
		t.Helper()
		rows, err := l.DB.QueryContext(l.ctx, base+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var entries []entry
		for rows.Next() {
			var e entry
			if err := rows.Scan(&e.id, &e.updated); err != nil {
				t.Fatal(err)
			}
			entries = append(entries, e)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return entries
	}
	wake := func(batch []entry) {
		t.Helper()
		for _, e := range batch {
			if err := l.server.wake(l.ctx, e.id); err != nil {
				t.Fatal(err)
			}
		}
	}
	pending := func() bool {
		t.Helper()
		var b bool
		if err := l.DB.QueryRowContext(l.ctx, "SELECT start_pending FROM runs WHERE id=$1", l.queue).Scan(&b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	for range 3 {
		wake(page("ORDER BY updated LIMIT 100"))
	}
	if !pending() || len(q.signals) != 100 {
		t.Fatal("expected a pending start behind 100 dirty rows")
	}
	for id, n := range q.signals {
		if n != 3 {
			t.Fatal(id, n)
		}
	}
	// With tied timestamps, a time-only cursor jumps past 92
	// unattempted Questions when the caller runs out of time at eight.
	first := page("ORDER BY updated,run_id LIMIT 100")
	skipped := page("WHERE updated>$1 ORDER BY updated LIMIT 100", first[7].updated)
	if len(skipped) != 1 || skipped[0].id != l.queue {
		t.Fatal(skipped)
	}
	clear(q.signals)
	var last entry
	const forward = "WHERE (updated,run_id)>($1,$2) ORDER BY updated,run_id LIMIT 100"
	for pass := 1; pass <= 13; pass++ {
		batch := page(forward, last.updated, last.id)
		if len(batch) == 0 {
			t.Fatal("unexpected end of page sequence")
		}
		attempted := batch[:min(8, len(batch))]
		wake(attempted)
		last = attempted[len(attempted)-1]
		if pass == 1 {
			// A late commit can expose work older than the current cursor.
			l.exec("INSERT INTO runs(id,revision,input) SELECT 'late',revision,input FROM runs WHERE id='q0'")
			l.exec("INSERT INTO questions(run_id,state,updated) SELECT 'late',state,updated-interval '1 second' FROM questions WHERE run_id='q0'")
		}
		if pending() != (pass < 13) {
			t.Fatal(pass, last)
		}
	}
	if len(q.signals) != 100 || q.signals["late"] != 0 {
		t.Fatal("missed questions", len(q.signals))
	}
	if err := l.temporal.GetWorkflow(l.ctx, l.queue, "").Get(l.ctx, nil); err != nil {
		t.Fatal(err)
	}
	if len(page(forward, last.updated, last.id)) != 0 {
		t.Fatal("expected end of scan")
	}
	wrapped := page("ORDER BY updated,run_id LIMIT 100")
	wake(wrapped[:8])
	if q.signals["late"] != 1 || len(q.signals) != 101 {
		t.Fatal("missed late row after wrap")
	}
	t.Log("first page repeated 300 signals, cursor reached start on pass 13 with 100 distinct signals")
}
