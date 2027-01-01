package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

// The candidate disappears during AcceptAnswer or Withdraw. Capture its
// identity while both sides of the transition are still visible.
func TestQuestionReceipt(t *testing.T) {
	l := newLab(t)
	l.exec(`CREATE TABLE answer_receipts(run_id text,command text,outcome text,primary key(run_id,command));
 CREATE FUNCTION capture_answer() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
 INSERT INTO answer_receipts VALUES(NEW.run_id,OLD.state#>>'{candidate,id}',
 CASE WHEN NEW.state->>'stage'='Withdrawn' THEN 'withdrawn'
 WHEN NEW.state->'answerVersion'<>OLD.state->'answerVersion' THEN 'applied'
 ELSE 'rejected' END);
 RETURN NEW;
 END $$;
 CREATE TRIGGER capture AFTER UPDATE ON questions FOR EACH ROW
 WHEN (OLD.state ? 'candidate' AND NOT (NEW.state ? 'candidate')) EXECUTE FUNCTION capture_answer()`)
	var baseline string
	for _, order := range []string{"ab", "ba", "apply"} {
		id := l.queue + order
		openQuestion(t, l.ctx, l.server, id)
		submit := func(e question.Event, fresh bool) {
			t.Helper()
			got, err := question.Submit(l.ctx, l.DB, id, e)
			if err != nil || got != fresh {
				t.Fatal(e, got, err)
			}
		}
		effect := func(name string) ir.Call {
			t.Helper()
			var seq int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT (state->>'seq')::int FROM questions WHERE run_id=$1", id).Scan(&seq); err != nil {
				t.Fatal(err)
			}
			c := ir.Call{Activity: name, Token: fmt.Sprintf("%s-%d", name, seq)}
			c.Input = ir.Value{Data: map[string]any{"seq": seq}}
			return c
		}
		run := func(c ir.Call) {
			t.Helper()
			r, err := question.Execute(l.ctx, l.DB, id, c)
			if err != nil || r.Superseded {
				t.Fatal(c, err, r)
			}
		}
		run(effect("FindAnswers"))
		run(effect("SendQuestion"))
		answer := question.Event{Kind: "answer", ID: order[:1], Author: "operator", Text: "same", Version: 1, Source: "local", Present: order == "apply"}
		readReceipts := func() []string {
			t.Helper()
			res := httptest.NewRecorder()
			l.api().ServeHTTP(res, httptest.NewRequestWithContext(l.ctx, "GET", "http://127.0.0.1:8090/api/runs/"+id, nil))
			var data struct {
				Receipts []struct {
					ID, Kind, Outcome string
					AnswerVersion     int
				}
			}
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &data) != nil {
				t.Fatal(res.Code, res.Body.String())
			}
			var values []string
			for _, r := range data.Receipts {
				if r.Kind == "answer" {
					values = append(values, fmt.Sprintf("%s=%s@%d", r.ID, r.Outcome, r.AnswerVersion))
				}
			}
			return values
		}
		submit(answer, true)
		submit(answer, false)
		if got := readReceipts(); fmt.Sprint(got) != "["+answer.ID+"=pending@0]" {
			t.Fatal(got)
		}
		accept := effect("AcceptAnswer")
		if order == "apply" {
			// Force the receipt write to fail after the state update.
			l.exec("INSERT INTO answer_receipts VALUES($1,'a','collision')", id)
			_, err := question.Execute(l.ctx, l.DB, id, accept)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.Code != "23505" {
				t.Fatal(err)
			}
			var pending bool
			err = l.DB.QueryRowContext(l.ctx, `SELECT state#>>'{candidate,id}'='a' AND state->>'answerVersion'='0'
			 AND NOT EXISTS(SELECT FROM question_wakes WHERE run_id=$1)
			 AND NOT EXISTS(SELECT FROM question_effects WHERE run_id=$1 AND token=$2)
			 FROM questions WHERE run_id=$1`, id, accept.Token).Scan(&pending)
			if err != nil || !pending {
				t.Fatal(pending, err)
			}
			l.exec("DELETE FROM answer_receipts WHERE run_id=$1 AND outcome='collision'", id)
		}
		run(accept)
		run(accept)
		if order == "apply" {
			answer.ID = "b"
			answer.Base = 1
			submit(answer, true)
			run(effect("AcceptAnswer"))
		} else {
			answer.ID = order[1:]
			submit(answer, true)
			stale := effect("AcceptAnswer")
			submit(question.Event{Kind: "withdraw", ID: "end"}, true)
			if r, err := question.Execute(l.ctx, l.DB, id, stale); err != nil || !r.Superseded {
				t.Fatal(r, err)
			}
			run(effect("Withdraw"))
		}
		submit(answer, false)
		var receipts, projection string
		err := l.DB.QueryRowContext(l.ctx, `SELECT
 (SELECT string_agg(command||'='||outcome,',' ORDER BY command) FROM answer_receipts WHERE run_id=$1),
 jsonb_build_array(state-'sent',dirty,
 (SELECT jsonb_object_agg(id,payload) FROM question_deliveries WHERE run_id=$1),
 (SELECT jsonb_object_agg(token,result #- '{Value,data,now}' #- '{Value,data,due}') FROM question_effects WHERE run_id=$1),
 (SELECT jsonb_object_agg(seq,result-'sent') FROM question_wakes WHERE run_id=$1))::text
 FROM questions WHERE run_id=$1`, id).Scan(&receipts, &projection)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]string{"ab": "a=rejected,b=withdrawn", "ba": "a=withdrawn,b=rejected", "apply": "a=applied,b=applied"}
		if receipts != want[order] {
			t.Fatal(order, receipts)
		}
		wantAPI := map[string]string{"ab": "[a=rejected@0 b=withdrawn@0]", "ba": "[a=withdrawn@0 b=rejected@0]", "apply": "[a=applied@1 b=applied@2]"}
		if got := readReceipts(); fmt.Sprint(got) != wantAPI[order] {
			t.Fatal(got)
		}
		t.Log(order, receipts)
		if order == "ab" {
			baseline = projection
		}
		if order == "ba" && baseline != projection {
			t.Fatal("projections diverged", baseline, projection)
		}
	}
}
