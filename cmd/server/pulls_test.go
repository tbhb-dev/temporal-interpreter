package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/pressly/goose/v3"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Uses a fresh schema, subject, queue and workflow ID. The only simulated
// dependency is the GitHub read. No credentials or live model calls.
func TestPullPipeline(t *testing.T) {
	if os.Getenv("PULL_INTEGRATION") != "1" {
		t.Skip("set PULL_INTEGRATION=1 with local Compose running")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	n := time.Now().UnixNano()
	key := fmt.Sprintf("pulltest%d", n)
	const dsn = "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable"
	db, err := sql.Open("pgx", dsn+"&search_path="+key)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.ExecContext(ctx, "CREATE SCHEMA "+key); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP SCHEMA " + key + " CASCADE")
	if err = goose.Up(db, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	nc, err := nats.Connect(nats.DefaultURL)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	c, err := client.Dial(client.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := &server{Store: &runtime.Store{DB: db, NATS: nc}, temporal: c, secret: []byte("fixture")}
	raw, err := os.ReadFile("../../examples/pull-events.json")
	if err != nil {
		t.Fatal(err)
	}
	rev, err := s.saveRaw(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("a", 40)
	current := pull.Snapshot{Number: 7, Head: head}
	s.pulls = &pulls{revision: rev, queue: key, subject: key, required: map[string]bool{"slugify": true}, lookup: func(context.Context, pull.Observation) ([]pull.Snapshot, error) { return []pull.Snapshot{current}, nil }}
	id := fmt.Sprintf("pull-%d-7", n)
	start := func() worker.Worker {
		w := worker.New(c, key, worker.Options{})
		w.RegisterWorkflow(runtime.PullOwner)
		w.RegisterWorkflow(runtime.PullRepair)
		w.RegisterActivity(s.NextPull)
		w.RegisterActivity(s.CommitPull)
		w.RegisterActivity(s.PrepareRepair)
		if err := w.Start(); err != nil {
			t.Fatal(err)
		}
		return w
	}
	send := func(kind, delivery, fields string, want int) {
		b := fmt.Sprintf(`{"installation":{"id":2},"repository":{"id":%d,"full_name":"%s"},%s}`, n, pull.Repository, fields)
		mac := hmac.New(sha256.New, s.secret)
		mac.Write([]byte(b))
		r := httptest.NewRequest("POST", "/", strings.NewReader(b))
		r.Header.Set("X-GitHub-Event", kind)
		r.Header.Set("X-GitHub-Delivery", delivery)
		r.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
		w := httptest.NewRecorder()
		s.webhook().ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s: %d %s", delivery, w.Code, w.Body.String())
		}
	}
	drain := func() {
		for {
			more, err := s.dispatchPull(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				return
			}
		}
	}
	wait := func(want string) {
		t.Helper()
		for {
			var got string
			err := db.QueryRowContext(ctx, `SELECT concat(
    (SELECT count(*) FROM pull_inbox WHERE disposition IS NOT NULL),'/',
    (SELECT count(*) FROM pull_repairs),'/',
    (SELECT count(*) FROM pull_repairs WHERE status='prepared'),'/',
    (SELECT count(*) FROM pull_inbox WHERE repair_id IS NOT NULL))`).Scan(&got)
			if err != nil {
				t.Fatal(err)
			}
			if got == want {
				return
			}
			select {
			case <-ctx.Done():
				t.Fatalf("got %s want %s", got, want)
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
	job := fmt.Sprintf(`"action":"completed","workflow_job":{"id":31,"name":"slugify","conclusion":"failure","head_sha":"%s"}`, head)
	review := fmt.Sprintf(`"action":"submitted","pull_request":{"number":7},"review":{"id":42,"commit_id":"%s","state":"changes_requested"}`, head)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Go(func() { send("workflow_job", "one", job, 202) })
		wg.Go(func() { send("pull_request_review", "two", review, 202) })
	}
	wg.Wait()
	send("workflow_job", "one", job+" ", 409)
	send("workflow_job", "different-delivery", job, 202)
	drain() // No subscriber. The sweep must recover both reasons.
	if err = nc.Flush(); err != nil {
		t.Fatal(err)
	}
	s.sweepPulls()
	w := start()
	wait("2/1/1/2")
	record := httptest.NewRecorder()
	s.api().ServeHTTP(record, httptest.NewRequest("GET", "http://127.0.0.1:8090/api/deliveries", nil))
	var rows []struct {
		Delivery, Disposition string
		Step                  int `json:"first_step"`
		Repeats, Conflicts    int
	}
	if err = json.Unmarshal(record.Body.Bytes(), &rows); err != nil || len(rows) != 3 {
		t.Fatalf("deliveries: %.300s", record.Body.String())
	}
	for _, row := range rows {
		if row.Step < 1 || row.Delivery == "different-delivery" && row.Disposition != "duplicate" || row.Delivery == "one" && (row.Repeats != 1 || row.Conflicts != 1) {
			t.Fatalf("bad receipt %+v", row)
		}
	}
	w.Stop()
	sub, err := s.listenPulls()
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Unsubscribe()
	current.Head = strings.Repeat("b", 40)
	if _, err = db.ExecContext(ctx, "INSERT INTO pull_finishes(repair_id,status,commit_sha) SELECT id,'published',$1 FROM pull_repairs", current.Head); err != nil {
		t.Fatal(err)
	}
	receipt := func(want string) {
		t.Helper()
		var got string
		if err := db.QueryRowContext(ctx, "SELECT status||coalesce(ci_job,'') FROM pull_finishes").Scan(&got); err != nil || got != want {
			t.Fatalf("receipt %s want %s: %v", got, want, err)
		}
	}
	send("workflow_job", "late", strings.Replace(job, "31", "32", 1), 202)
	drain() // real NATS subscriber signals while the worker is down
	w = start()
	defer w.Stop()
	wait("3/1/0/2")
	var reasons, stale int
	if err = db.QueryRowContext(ctx, `SELECT count(distinct reason->>'tag'),count(*) FILTER (WHERE disposition='archiveStale') FROM pull_inbox`).Scan(&reasons, &stale); err != nil || reasons != 2 || stale != 1 {
		t.Fatalf("reasons=%d stale=%d err=%v", reasons, stale, err)
	}
	receipt("published")
	completion := func(number, conclusion string) {
		fields := strings.NewReplacer("31", number, head, current.Head, "failure", conclusion).Replace(job)
		send("workflow_job", "receipt-"+number, fields, 202)
		drain()
	}
	completion("35", "cancelled")
	receipt("published")
	completion("36", "success")
	receipt("ci_successjob/36")
	send("workflow_job", "current", strings.ReplaceAll(strings.Replace(job, "31", "33", 1), head, current.Head), 202)
	drain()
	wait("6/2/1/3")
	current.Head = strings.Repeat("c", 40)
	send("workflow_job", "over-budget", strings.ReplaceAll(strings.Replace(job, "31", "34", 1), head, current.Head), 202)
	drain()
	wait("7/2/0/3")
	var questions int
	if err = db.QueryRowContext(ctx, "SELECT count(*) FROM questions q JOIN pull_owners o ON q.run_id=o.question_id WHERE q.dirty").Scan(&questions); err != nil || questions != 1 {
		t.Fatalf("expected one pending budget question, got %d: %v", questions, err)
	}
	current.Closed = true
	send("pull_request", "closed", fmt.Sprintf(`"action":"closed","pull_request":{"number":7,"head":{"sha":"%s"}}`, current.Head), 202)
	drain()
	wait("8/2/0/3")
	var dropped bool
	if err = db.QueryRowContext(ctx, "SELECT (state->>'drop')::boolean FROM questions").Scan(&dropped); err != nil || !dropped {
		t.Fatal("stale budget question remained open", err)
	}
	receipt("ci_successjob/36")
	if err = c.GetWorkflow(ctx, id, "").Get(ctx, nil); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.api().ServeHTTP(rec, httptest.NewRequest("GET", "http://127.0.0.1:8090/api/runs/"+id, nil))
	var detail struct {
		Pull struct {
			Inbox   []struct{ Disposition string }
			Repairs []any
		}
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &detail); err != nil || len(detail.Pull.Repairs) != 2 || len(detail.Pull.Inbox) != 8 || detail.Pull.Inbox[1].Disposition != "budgetExhausted" {
		t.Fatalf("bad run detail: %.180s", rec.Body.String())
	}
}
