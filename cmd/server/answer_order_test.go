package main

import (
	"errors"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

func TestAnswerOrder(t *testing.T) {
	for _, mode := range []string{"before-allocation", "after-allocation", "serialized"} {
		t.Run(mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			call := func(id, op string, seq int) error {
				r, err := question.Execute(l.ctx, l.DB, id, ir.Call{Activity: op, Token: op, Input: ir.Value{Data: map[string]any{"seq": seq}}})
				if r.Superseded {
					return errors.New("unexpected supersession")
				}
				return err
			}
			for _, id := range []string{"A", "B"} {
				openQuestion(t, l.ctx, l.server, id)
				must(call(id, "FindAnswers", 0))
				must(call(id, "SendQuestion", 1))
				ok, err := question.Submit(l.ctx, l.DB, id, question.Event{Kind: "answer", ID: "reply", Author: "operator", Text: id, Version: 1, Source: "local", Present: true})
				if err != nil || !ok {
					t.Fatal(err, ok)
				}
			}
			l.exec(`ALTER TABLE question_wakes ADD COLUMN ordinal bigserial;
 CREATE TABLE finish_gate(id int);
 CREATE FUNCTION pause_a() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN INSERT INTO finish_gate VALUES(1); RETURN NEW; END $$`)
			if mode == "before-allocation" {
				l.exec(`CREATE TRIGGER pause AFTER UPDATE ON questions FOR EACH ROW WHEN (NEW.run_id='A') EXECUTE FUNCTION pause_a()`)
			} else {
				l.exec(`CREATE TRIGGER pause AFTER INSERT ON question_wakes FOR EACH ROW WHEN (NEW.run_id='A') EXECUTE FUNCTION pause_a()`)
			}
			if mode == "serialized" {
				// One matching group in this schema. Acquire before allocating the wake ordinal.
				l.exec(`CREATE TABLE matching_group(id int);
 INSERT INTO matching_group VALUES(1);
 CREATE FUNCTION serialize_answers() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM 1 FROM matching_group FOR UPDATE; RETURN NEW; END $$;
 CREATE TRIGGER serialize AFTER UPDATE ON questions FOR EACH ROW
 WHEN (OLD.state->>'answerVersion' IS DISTINCT FROM NEW.state->>'answerVersion') EXECUTE FUNCTION serialize_answers()`)
			}
			gate, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer gate.Rollback()
			_, err = gate.ExecContext(l.ctx, "LOCK TABLE finish_gate IN ACCESS EXCLUSIVE MODE")
			must(err)
			var pid, aPID int
			must(gate.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
			// Establish both writer backends before observing blocked sessions.
			conn, err := l.DB.Conn(l.ctx)
			must(err)
			must(l.DB.PingContext(l.ctx))
			must(conn.Close())
			a, b := make(chan error, 1), make(chan error, 1)
			go func() { a <- call("A", "AcceptAnswer", 3) }()
			waitForBlockedWriter(t, l.ctx, gate, pid)
			must(gate.QueryRowContext(l.ctx, "SELECT pid FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid))", pid).Scan(&aPID))
			go func() { b <- call("B", "AcceptAnswer", 3) }()
			visible := "B"
			if mode == "serialized" {
				waitForBlockedWriter(t, l.ctx, gate, aPID)
				visible = ""
			} else {
				must(<-b)
			}
			var during string
			must(gate.QueryRowContext(l.ctx, "SELECT coalesce(string_agg(run_id,','),'') FROM question_wakes").Scan(&during))
			must(gate.Commit())
			must(<-a)
			if mode == "serialized" {
				must(<-b)
			}
			openQuestion(t, l.ctx, l.server, "target")
			l.exec(`UPDATE questions SET state=jsonb_set(state,'{ask,launch}','true')||'{"launch":true}'::jsonb WHERE run_id='target'`)
			must(call("target", "FindAnswers", 0))
			var offered string
			must(l.DB.QueryRowContext(l.ctx, "SELECT state->>'prior' FROM questions WHERE run_id='target'").Scan(&offered))
			byWake := latestAnswerWake(t, l)
			t.Logf("visible during pause=%q offered=%s byWake=%s", during, offered, byWake)
			want := "B"
			if mode == "before-allocation" {
				want = "A"
			}
			if during != visible || offered != "B" || byWake != want {
				t.Fatal(during, offered, byWake)
			}
		})
	}
}
