package main

import (
	"context"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/runtime"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
)

// Interpose after wake has read its row and before Temporal sees it.
type delayedQuestion struct {
	client.Client
	settle func()
}

func (d delayedQuestion) SignalWithStartWorkflow(ctx context.Context, id, name string, value any, opts client.StartWorkflowOptions, w any, args ...any) (client.WorkflowRun, error) {
	d.settle()
	return d.Client.SignalWithStartWorkflow(ctx, id, name, value, opts, w, args...)
}

func TestLateQuestion(t *testing.T) {
	for _, mode := range []string{"fresh-scan", "delayed-wake"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			l.exec("ALTER TABLE question_wakes ADD COLUMN ordinal bigserial")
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
			must(w.Start())
			defer w.Stop()
			l.temporal = wakeClient{l.temporal, l.queue}
			old, newer := l.queue+"-old", l.queue+"-new"
			apply := func(id, op string) {
				t.Helper()
				var seq int
				must(l.DB.QueryRowContext(l.ctx, "SELECT state->>'seq' FROM questions WHERE run_id=$1", id).Scan(&seq))
				result, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: op, Token: op, Input: ir.Value{Data: map[string]any{"seq": seq}}})
				must(err)
				if result.Superseded {
					t.Fatal(op)
				}
			}
			for _, id := range []string{old, newer} {
				openQuestion(t, l.ctx, l.server, id)
				apply(id, "FindAnswers")
				apply(id, "SendQuestion")
				fresh, err := question.Submit(l.ctx, l.DB, id, question.Event{Kind: "answer", ID: "reply", Author: "operator", Text: id, Version: 1, Source: "local", Present: true})
				must(err)
				if !fresh {
					t.Fatal("missing submission")
				}
			}
			settle := func() {
				for _, id := range []string{old, newer} {
					must(l.server.wake(l.ctx, id))
					must(l.temporal.GetWorkflow(l.ctx, id, "").Get(l.ctx, nil))
				}
			}
			if mode == "delayed-wake" {
				delayed := *l.server
				delayed.temporal = delayedQuestion{l.temporal, settle}
				must(delayed.wake(l.ctx, old))
			} else {
				settle()
				must(l.server.wake(l.ctx, old))
			}
			must(l.temporal.GetWorkflow(l.ctx, old, "").Get(l.ctx, nil))
			var runs, wakes, version int
			var dirty bool
			must(l.DB.QueryRowContext(l.ctx, `SELECT
 (SELECT count(DISTINCT payload->>'temporalRun') FROM events WHERE run_id=$1 AND phase='completed'),
 (SELECT count(*) FROM question_wakes WHERE run_id=$1),state->>'answerVersion',dirty
 FROM questions WHERE run_id=$1`, old).Scan(&runs, &wakes, &version, &dirty))
			target := l.queue + "-target"
			openQuestion(t, l.ctx, l.server, target)
			l.exec(`UPDATE questions SET state=jsonb_set(state,'{ask,launch}','true')||'{"launch":true}'::jsonb WHERE run_id=$1`, target)
			apply(target, "FindAnswers")
			var offered string
			must(l.DB.QueryRowContext(l.ctx, "SELECT state->>'prior' FROM questions WHERE run_id=$1", target).Scan(&offered))
			byWake := latestAnswerWake(t, l)
			want, count := newer, 1
			if mode == "delayed-wake" {
				want, count = old, 2
			}
			t.Logf("runs=%d answerVersion=%d wakes=%d choseOld=%t wakeChoseOld=%t", runs, version, wakes, offered == old, byWake == old)
			if runs != count || wakes != 1 || version != 1 || dirty || offered != want || byWake != newer {
				t.Fatal(offered, runs, wakes, version, dirty)
			}
		})
	}
}

// Both sources have identical prompts, subjects and assignees.
func latestAnswerWake(t *testing.T, l *lab) string {
	t.Helper()
	var answer string
	var eligible int
	err := l.DB.QueryRowContext(l.ctx, `SELECT q.state->>'answer',count(*) OVER ()
 FROM questions q JOIN question_wakes w USING(run_id)
 WHERE q.state->>'stage'='Answered' AND q.state->>'pending'='false'
 AND q.state->>'answerVersion'=w.result->>'answerVersion'
 ORDER BY w.ordinal DESC LIMIT 1`).Scan(&answer, &eligible)
	if err != nil || eligible != 2 {
		t.Fatal(err, eligible)
	}
	return answer
}
