package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/worker"
)

func TestOfferReply(t *testing.T) {
	l := newLab(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	w := worker.New(l.temporal, l.queue, worker.Options{})
	w.RegisterWorkflow(runtime.InterpretV2)
	w.RegisterActivity(l.BeginV2)
	w.RegisterActivity(l.Record)
	w.RegisterActivity(l.InvokeV2)
	l.temporal = wakeClient{l.temporal, l.queue}
	cases := []struct {
		first, second, stage string
	}{
		{"enough", "", "Withdrawn"},
		{"ask", "", "Open"},
		{"enough", "ask", "Open"},
		{"ask", "enough", "Withdrawn"},
		{"", "", "Open"},
	}
	post := func(id, key, kind string, status int, body string) {
		t.Helper()
		raw := fmt.Sprintf(`{"id":%q,"kind":%q,"version":1}`, key, kind)
		req := httptest.NewRequestWithContext(l.ctx, "POST", "/api/runs/"+id+"/question", strings.NewReader(raw))
		req.SetPathValue("id", id)
		resp := httptest.NewRecorder()
		l.questionEvent(resp, req)
		if resp.Code != status || strings.TrimSpace(resp.Body.String()) != body {
			t.Fatal(id, key, kind, resp.Code, resp.Body.String())
		}
	}
	for _, tc := range cases {
		id := l.queue + "-" + tc.first + "-" + tc.second
		openQuestion(t, l.ctx, l.server, id)
		l.exec(`UPDATE runs SET input=jsonb_set(input,'{data,launch}','true') WHERE id=$1`, id)
		l.exec(`UPDATE questions SET state=jsonb_set(state,'{ask,launch}','true') ||
 '{"launch":true,"stage":"Offering","priorId":"source","prior":"prior answer","seq":2}'::jsonb ||
 jsonb_build_object('due',extract(epoch FROM now())::bigint+600) WHERE run_id=$1`, id)
		if tc.first != "" {
			post(id, "one", tc.first, 200, `{"accepted":true}`)
		}
		if tc.second != "" {
			post(id, "two", tc.second, 200, `{"accepted":true}`)
		}
		// Move the deadline past the queued replies before any worker polls.
		l.exec(`UPDATE questions SET state=jsonb_set(state,'{due}','1') WHERE run_id=$1`, id)
		if tc.first != "" {
			post(id, "one", tc.first, 200, `{"accepted":false}`)
		}
		if tc.second != "" {
			post(id, "one", tc.second, 409, "delivery ID already used with different data")
		}
		post(id, "late", "enough", 409, "offer expired")
		if tc.first == "" {
			must(l.server.wake(l.ctx, id))
		}
	}
	must(w.Start())
	defer w.Stop()
	for _, tc := range cases {
		id := l.queue + "-" + tc.first + "-" + tc.second
		run := l.temporal.GetWorkflow(l.ctx, id, "")
		if tc.stage == "Open" {
			waitForPhase(t, l.ctx, l.server, id, "sleeping", 0)
		} else {
			must(run.Get(l.ctx, nil))
		}
		var stage, reply string
		var deliveries int
		must(l.DB.QueryRowContext(l.ctx, `SELECT state->>'stage',state->>'reply',
 (SELECT count(*) FROM question_deliveries WHERE run_id=$1) FROM questions WHERE run_id=$1`, id).Scan(&stage, &reply, &deliveries))
		t.Logf("first=%q second=%q deliveries=%d reply=%q stage=%s", tc.first, tc.second, deliveries, reply, stage)
		last, count := tc.first, 1
		if tc.first == "" {
			count = 0
		} else if tc.second != "" {
			last, count = tc.second, 2
		}
		if stage != tc.stage || reply != last || deliveries != count {
			t.Fatal(stage, reply, deliveries)
		}
		if stage == "Open" {
			post(id, "cleanup", "withdraw", 200, `{"accepted":true}`)
			must(run.Get(l.ctx, nil))
		}
	}
}

// Both calls arrive before expiry and finish after it. Stop one on the
// initial row read and the other on receipt insertion after validation.
func TestOfferLock(t *testing.T) {
	l := newLab(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"read", "insert"} {
		openQuestion(t, l.ctx, l.server, id)
	}
	due := time.Now().Add(3 * time.Second).Unix()
	l.exec(`UPDATE questions SET state=jsonb_set(state,'{ask,launch}','true') ||
 '{"launch":true,"stage":"Offering","priorId":"source","prior":"prior answer","seq":2}'::jsonb ||
 jsonb_build_object('due',$1::bigint)`, due)
	read, err := l.DB.BeginTx(l.ctx, nil)
	must(err)
	defer read.Rollback()
	insert, err := l.DB.BeginTx(l.ctx, nil)
	must(err)
	defer insert.Rollback()
	var readPID, insertPID int
	must(read.QueryRowContext(l.ctx, "SELECT pg_backend_pid() FROM questions WHERE run_id='read' FOR UPDATE").Scan(&readPID))
	_, err = insert.ExecContext(l.ctx, "LOCK TABLE question_deliveries IN SHARE MODE")
	must(err)
	must(insert.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&insertPID))
	reply := question.Event{ID: "one", Kind: "enough", Version: 1}
	type result struct {
		fresh bool
		err   error
	}
	submit := func(id string, ch chan result) {
		fresh, err := question.Submit(l.ctx, l.DB, id, reply)
		ch <- result{fresh, err}
	}
	early, late := make(chan result, 1), make(chan result, 1)
	must(l.DB.PingContext(l.ctx))
	go submit("read", early)
	waitForBlockedWriter(t, l.ctx, read, readPID)
	must(l.DB.PingContext(l.ctx))
	go submit("insert", late)
	waitForBlockedWriter(t, l.ctx, insert, insertPID)
	if time.Now().Unix() >= due {
		t.Fatal("missed pre-expiry barrier")
	}
	time.Sleep(time.Until(time.Unix(due, 0)))
	must(insert.Commit())
	must(read.Commit())
	r, i := <-early, <-late
	var receipt string
	must(l.DB.QueryRowContext(l.ctx, "SELECT string_agg(run_id,',') FROM question_deliveries").Scan(&receipt))
	t.Logf("row wait=%v insert wait=%t receipt=%s", r.err, i.fresh, receipt)
	if r.fresh || r.err == nil || r.err.Error() != "offer expired" || !i.fresh || i.err != nil || receipt != "insert" {
		t.Fatal(r, i, receipt)
	}
}
