package main

import (
	"errors"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// The consumer has already counted wake 4. Can a locking reader certify it
// while the replacement transaction is between updating state and waking?
func TestAnswerLock(t *testing.T) {
	l := newLab(t)
	id := l.queue
	openQuestion(t, l.ctx, l.server, id)
	call := func(name string, seq int) error {
		c := ir.Call{Activity: name, Token: name}
		if seq == 5 {
			c.Token = "replacement"
		}
		c.Input = ir.Value{Data: map[string]any{"seq": seq}}
		r, err := question.Execute(l.ctx, l.DB, id, c)
		if r.Superseded {
			return errors.New("unexpected supersession")
		}
		return err
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(call("FindAnswers", 0))
	must(call("SendQuestion", 1))
	for i, text := range []string{"approve", "changes"} {
		ok, err := question.Submit(l.ctx, l.DB, id, question.Event{ID: text, Kind: "answer", Version: 1, Base: i, Text: text, Author: "operator", Source: "local", Present: true})
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		if i == 0 {
			must(call("AcceptAnswer", 3))
		}
	}

	barrier, err := l.DB.BeginTx(l.ctx, nil)
	must(err)
	defer barrier.Rollback()
	_, err = barrier.ExecContext(l.ctx, "LOCK TABLE question_wakes IN SHARE MODE")
	must(err)
	var pid int
	must(barrier.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
	reader, err := l.DB.BeginTx(l.ctx, nil)
	must(err)
	defer reader.Rollback()
	// Establish all three backends before the first pg_stat_activity
	// snapshot in the barrier transaction.
	must(l.DB.PingContext(l.ctx))
	writer := make(chan error, 1)
	go func() { writer <- call("AcceptAnswer", 5) }()
	waitForBlockedWriter(t, l.ctx, barrier, pid)
	var writerPID int
	must(barrier.QueryRowContext(l.ctx, "SELECT pid FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid))", pid).Scan(&writerPID))

	const view = `SELECT (state->>'pending')::boolean,(state->>'answerVersion')::int,
 (SELECT max(seq) FROM question_wakes WHERE run_id=$1) FROM questions WHERE run_id=$1`
	type observed struct {
		pending       bool
		version, wake int
	}
	var before, joined, after observed
	must(l.DB.QueryRowContext(l.ctx, view, id).Scan(&before.pending, &before.version, &before.wake))
	done := make(chan error, 1)
	go func() {
		done <- reader.QueryRowContext(l.ctx, view+" FOR UPDATE", id).Scan(&joined.pending, &joined.version, &joined.wake)
	}()
	waitForBlockedWriter(t, l.ctx, barrier, writerPID)
	must(barrier.Commit())
	must(<-writer)
	must(<-done)
	must(reader.QueryRowContext(l.ctx, view, id).Scan(&after.pending, &after.version, &after.wake))
	must(reader.Commit())
	t.Logf("before=%+v locking=%+v after=%+v", before, joined, after)
	if before != (observed{true, 1, 4}) || joined != (observed{false, 2, 4}) || after != (observed{false, 2, 6}) {
		t.Fatal("unexpected version pairing")
	}
}
