package question

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/examples"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

func load(ctx context.Context, tx *sql.Tx, id string) (Record, error) {
	var b []byte
	var q Record
	if err := tx.QueryRowContext(ctx, "SELECT state FROM questions WHERE run_id=$1 FOR UPDATE", id).Scan(&b); err != nil {
		return q, err
	}
	err := json.Unmarshal(b, &q)
	return q, err
}
func save(ctx context.Context, tx *sql.Tx, id string, q Record, dirty bool) error {
	b, err := json.Marshal(q)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE questions SET state=$2,dirty=$3,updated=now() WHERE run_id=$1", id, b, dirty)
	return err
}

// Commit the command before the wake. The server redelivers wake hints
// until ReadQuestion observes the record under the same row lock.
func Submit(ctx context.Context, db *sql.DB, id string, e Event) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	q, err := load(ctx, tx, id)
	if err != nil {
		return false, err
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return false, err
	}
	var same bool
	err = tx.QueryRowContext(ctx, "SELECT payload=$3::jsonb FROM question_deliveries WHERE run_id=$1 AND id=$2", id, e.ID, raw).Scan(&same)
	if err == nil {
		if !same {
			return false, fmt.Errorf("delivery ID already used with different data")
		}
		return false, nil
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	if q.Stage == "Offering" && (e.Kind == "ask" || e.Kind == "enough") && time.Now().Unix() >= q.Due {
		return false, fmt.Errorf("offer expired")
	}
	if err = q.Receive(e); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO question_deliveries(run_id,id,payload) VALUES($1,$2,$3)", id, e.ID, raw); err != nil {
		return false, err
	}
	if err = save(ctx, tx, id, q, true); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

type Result = ir.Result

func Execute(ctx context.Context, db *sql.DB, id string, c ir.Call) (Result, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	q, err := load(ctx, tx, id)
	if err != nil {
		return Result{}, err
	}
	var result Result
	var b []byte
	err = tx.QueryRowContext(ctx, "SELECT result FROM question_effects WHERE run_id=$1 AND token=$2", id, c.Token).Scan(&b)
	if err == nil {
		err = json.Unmarshal(b, &result)
		return result, err
	}
	if err != sql.ErrNoRows {
		return result, err
	}
	now := time.Now().Unix()
	if c.Activity != "ReadQuestion" && fmt.Sprint(c.Input.Data["seq"]) != fmt.Sprint(q.Seq) {
		// A command won the race. Retire this pass without applying a stale write.
		return Result{Superseded: true}, nil
	}
	var priorID, prior string
	if c.Activity == "FindAnswers" && q.Launch {
		err = tx.QueryRowContext(ctx, `SELECT run_id,state->>'answer' FROM questions
 WHERE run_id<>$1 AND state->>'stage'='Answered' AND state->>'pending'='false'
 AND state->'ask'->>'subject'=$2 AND state->'ask'->>'text'=$3
 AND state->'ask'->>'assignee'=$4 ORDER BY updated DESC,run_id LIMIT 1`, id, q.Ask.Subject, q.Ask.Text, q.Ask.Assignee).Scan(&priorID, &prior)
		if err != nil && err != sql.ErrNoRows {
			return result, err
		}
	}
	candidate, before := q.Candidate, q.AnswerVersion
	if err = q.Apply(c.Activity, now, priorID, prior); err != nil {
		return result, err
	}
	if err = save(ctx, tx, id, q, false); err != nil {
		return result, err
	}
	if candidate != nil && q.Candidate == nil {
		outcome := "rejected"
		var version *int
		if q.Stage == "Withdrawn" {
			outcome = "withdrawn"
		} else if q.AnswerVersion != before {
			outcome, version = "applied", &q.AnswerVersion
		}
		if _, err = tx.ExecContext(ctx, `UPDATE question_deliveries SET outcome=$3,answer_version=$4 WHERE run_id=$1 AND id=$2`, id, candidate.ID, outcome, version); err != nil {
			return result, err
		}
	}
	result.Value = q.SnapshotAt(now)
	b, err = json.Marshal(result)
	if err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO question_effects VALUES($1,$2,$3)", id, c.Token, b); err != nil {
		return result, err
	}
	if q.AnswerVersion != before || c.Activity == "Withdraw" {
		payload, _ := json.Marshal(q)
		if _, err = tx.ExecContext(ctx, "INSERT INTO question_wakes VALUES($1,$2,$3)", id, q.Seq, payload); err != nil {
			return result, err
		}
	}
	return result, tx.Commit()
}

// Open links a stable operator Question to the transaction that needs it.
// Redelivery preserves any answer already recorded for this ID.
func Open(ctx context.Context, tx *sql.Tx, id, subject, text string) error {
	v := ir.Value{Tag: "Ask", Data: map[string]any{"assignee": "operator", "launch": false, "reserved": true, "subject": subject,
		"text": text}}
	q, err := New(v)
	if err != nil {
		return err
	}
	input, _ := json.Marshal(v)
	state, _ := json.Marshal(q)
	revision := fmt.Sprintf("%x", sha256.Sum256(examples.Question))
	if _, err = tx.ExecContext(ctx, "INSERT INTO revisions(id,name,definition) VALUES($1,'Question',$2) ON CONFLICT DO NOTHING", revision, examples.Question); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO runs(id,revision,input) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", id, revision, input); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO questions(run_id,state) VALUES($1,$2) ON CONFLICT DO NOTHING", id, state)
	return err
}

// Withdraw an unanswered escalation when its pull generation ends. The
// Question workflow observes dirty in the same way as a submitted event.
func Withdraw(ctx context.Context, tx *sql.Tx, id string) error {
	q, err := load(ctx, tx, id)
	if err != nil {
		return err
	}
	if q.Drop || q.Stage == "Withdrawn" || q.Stage == "Answered" {
		return nil
	}
	if err = q.Receive(Event{Kind: "withdraw", ID: "superseded-" + id}); err != nil {
		return err
	}
	return save(ctx, tx, id, q, true)
}
