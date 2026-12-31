package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

func load(ctx context.Context, tx *sql.Tx, id string) (Record, error) {
	var raw []byte
	var r Record
	if err := tx.QueryRowContext(ctx, "SELECT state FROM reviews WHERE run_id=$1 FOR UPDATE", id).Scan(&raw); err != nil {
		return r, err
	}
	err := json.Unmarshal(raw, &r)
	return r, err
}

func save(ctx context.Context, tx *sql.Tx, id string, r Record, dirty bool) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE reviews SET state=$2,dirty=$3,question_id=nullif($4,''),updated=now() WHERE run_id=$1", id, raw, dirty, r.Question)
	return err
}

func Submit(ctx context.Context, db *sql.DB, id string, e Change) (bool, error) {
	if e.ID == "" {
		return false, fmt.Errorf("missing delivery ID")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	r, err := load(ctx, tx, id)
	if err != nil {
		return false, err
	}
	var version int
	err = tx.QueryRowContext(ctx, "SELECT version FROM review_deliveries WHERE run_id=$1 AND id=$2", id, e.ID).Scan(&version)
	if err == nil {
		if version != e.Version {
			return false, fmt.Errorf("delivery ID collision")
		}
		return false, nil
	}
	if err != sql.ErrNoRows {
		return false, err
	}
	if err = r.Advance(e.Version); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO review_deliveries VALUES($1,$2,$3)", id, e.ID, e.Version); err != nil {
		return false, err
	}
	if err = save(ctx, tx, id, r, true); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Create the waiter and its question in one commit. The existing dirty-record
// dispatcher starts the question even if the process dies after commit.
func ask(ctx context.Context, tx *sql.Tx, id string, r *Record) error {
	if r.Question != "" {
		return nil
	}
	r.Question = "operator-" + id
	return question.Open(ctx, tx, r.Question, r.Input.Subject, r.questionText())
}

func consume(ctx context.Context, tx *sql.Tx, id string, r *Record) error {
	var seq int
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT w.seq,w.result FROM reviews r JOIN question_wakes w ON r.question_id=w.run_id
 WHERE r.run_id=$1 AND w.seq>r.consumed ORDER BY w.seq DESC LIMIT 1`, id).Scan(&seq, &raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	var q question.Record
	if err = json.Unmarshal(raw, &q); err != nil {
		return err
	}
	if err = r.Answer(q.Answer, q.Stage == "Withdrawn"); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE reviews SET consumed=$2 WHERE run_id=$1", id, seq)
	return err
}

type Runner func(context.Context, Record) (Reply, error)

func Execute(ctx context.Context, db *sql.DB, id string, c ir.Call, run Runner, patch FactoryRunner) (question.Result, error) {
	if c.Activity == "PanelVote" || c.Activity == "ReviewPatch" {
		return vote(ctx, db, id, c, run)
	}
	var result question.Result
	var reply Reply
	var candidate Evidence
	var patchError error
	isPatch := c.Activity == "FetchIssue" || c.Activity == "BuildPatch" || c.Activity == "FixPatch" || c.Activity == "TestPatch"
	tally := c.Activity == "TallyPanel" || c.Activity == "DecidePatch"
	// Never hold a row lock across a model turn. The final transaction below
	// rechecks eligibility against any invalidation committed during the turn.
	launched := false
	for {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return result, err
		}
		defer tx.Rollback()
		r, err := load(ctx, tx, id)
		if err != nil {
			return result, err
		}
		var raw []byte
		err = tx.QueryRowContext(ctx, "SELECT result FROM review_effects WHERE run_id=$1 AND token=$2", id, c.Token).Scan(&raw)
		if err == nil {
			err = json.Unmarshal(raw, &result)
			return result, err
		}
		if err != sql.ErrNoRows {
			return result, err
		}
		if tally {
			if r.Stage == "Outdated" {
				return question.Result{Superseded: true}, nil
			}
			if err = r.Tally(c.Input); err != nil {
				return result, err
			}
		} else if !IsRead(c.Activity) && fmt.Sprint(c.Input.Data["seq"]) != fmt.Sprint(r.Seq) && !(launched && !isPatch && r.Stage == "Outdated") {
			return question.Result{Superseded: true}, nil
		}
		if isPatch && !launched {
			if !r.CanRun(c.Activity) || c.Token == "" {
				return result, fmt.Errorf("factory effect not eligible")
			}
			if r.Factory.Pending != "" {
				if r.Factory.Pending != c.Token || (c.Activity != "BuildPatch" && c.Activity != "FixPatch") {
					return result, fmt.Errorf("factory effect already reserved")
				}
				// Commit a typed failure before the first attempt can publish
				// late output. Never issue another prompt for this reservation.
				patchError = fmt.Errorf("interrupted turn has no durable patch")
			} else {
				r.Factory.Pending = c.Token
				if err = save(ctx, tx, id, r, false); err != nil {
					return result, err
				}
				if err = tx.Commit(); err != nil {
					return result, err
				}
				turn, cancel := context.WithTimeout(ctx, 270*time.Second)
				candidate, patchError = patch(turn, r)
				cancel()
				if ctx.Err() != nil {
					return result, ctx.Err()
				}
				launched = true
				continue
			}
		}
		if c.Activity == "Judge" && !launched {
			if r.Policy != "" || r.Stage != "Judging" || !r.independent(r.Reviewer) || r.Reviewer == "operator" || r.Current != r.Input.Version {
				return result, fmt.Errorf("reviewer ineligible")
			}
			// Reserve under the review lock before crossing the provider boundary.
			// A retry after a lost response must never issue another prompt, even
			// when the new pass has a different Temporal invocation token.
			if r.PendingJudge != "" {
				r.Reviewer = "operator"
				r.Stage = "Asking"
				r.Note = "The previous agent turn has no durable verdict. Review this version manually."
				r.Seq++
				if err = ask(ctx, tx, id, &r); err != nil {
					return result, err
				}
				if err = save(ctx, tx, id, r, true); err != nil {
					return result, err
				}
				return question.Result{Superseded: true}, tx.Commit()
			}
			if c.Token == "" {
				return result, fmt.Errorf("missing judge operation ID")
			}
			r.PendingJudge = c.Token
			if err = save(ctx, tx, id, r, false); err != nil {
				return result, err
			}
			if err = tx.Commit(); err != nil {
				return result, err
			}
			reply, err = run(ctx, r)
			if ctx.Err() != nil {
				return result, ctx.Err()
			}
			if err != nil {
				reply = Reply{Note: err.Error()}
			}
			launched = true
			continue
		}
		if IsRead(c.Activity) && r.Stage == "Asking" {
			if err = consume(ctx, tx, id, &r); err != nil {
				return result, err
			}
		}
		if isPatch {
			if r.Factory.Pending != c.Token {
				return result, fmt.Errorf("lost factory reservation")
			}
			if err = r.ApplyPatch(c.Activity, candidate, patchError); err != nil {
				return result, err
			}
		} else if !tally {
			if c.Activity == "Judge" {
				if r.PendingJudge != c.Token {
					return result, fmt.Errorf("judge reservation changed")
				}
				r.PendingJudge = ""
			}
			if err = r.Apply(c.Activity, reply, time.Now().Unix()); err != nil {
				return result, err
			}
		}
		if c.Activity == "AskOperator" || c.Activity == "AskFactory" {
			if err = ask(ctx, tx, id, &r); err != nil {
				return result, err
			}
		}
		if err = save(ctx, tx, id, r, false); err != nil {
			return result, err
		}
		result.Value = r.Snapshot()
		raw, err = json.Marshal(result)
		if err != nil {
			return result, err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO review_effects VALUES($1,$2,$3)", id, c.Token, raw); err != nil {
			return result, err
		}
		return result, tx.Commit()
	}
}

// Reserve one seat before leaving the transaction. Siblings share the same
// review sequence and write disjoint votes. Only the tally advances the pass.
func vote(ctx context.Context, db *sql.DB, id string, c ir.Call, run Runner) (question.Result, error) {
	var result question.Result
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	r, err := load(ctx, tx, id)
	if err != nil {
		return result, err
	}
	seat := c.ID
	if r.Policy == "" || !slices.Contains(seats, seat) {
		return result, fmt.Errorf("unknown panel seat %s", seat)
	}
	if r.Factory != nil && (c.Activity != "ReviewPatch" || c.Input.Data["digest"] != r.Factory.Latest().Digest || !r.Factory.Latest().Passed) {
		return result, fmt.Errorf("untested or stale patch")
	}
	if saved, ok := r.Votes[seat]; ok {
		if saved.Verdict == "pending" {
			if fmt.Sprint(c.Input.Data["seq"]) != fmt.Sprint(r.Seq) {
				return result, fmt.Errorf("stale panel reservation")
			}
			// A duplicate delivery cannot tell whether the first prompt ran.
			// Settle once and let the join apply its usual quorum policy.
			saved = Reply{Verdict: "unavailable", Note: "Interrupted turn has no durable verdict"}
			r.Votes[seat] = saved
			if err = save(ctx, tx, id, r, false); err != nil {
				return result, err
			}
			return question.Result{Value: saved.value()}, tx.Commit()
		}
		return question.Result{Value: saved.value()}, nil
	}
	if r.Stage == "Outdated" {
		return question.Result{Value: Reply{Verdict: "unavailable", Note: "Subject retired"}.value()}, nil
	}
	if r.Stage != "Judging" || fmt.Sprint(c.Input.Data["seq"]) != fmt.Sprint(r.Seq) {
		return result, fmt.Errorf("panel is not judging")
	}
	if r.Votes == nil {
		r.Votes = map[string]Reply{}
	}
	reply := Reply{Verdict: "unavailable", Note: "Maker conflict or unknown maker"}
	if r.eligible(seat) || (r.Factory != nil && seat == "codex") {
		r.Votes[seat] = Reply{Verdict: "pending"}
		if err = save(ctx, tx, id, r, false); err != nil {
			return result, err
		}
		if err = tx.Commit(); err != nil {
			return result, err
		}
		if r.Provider == "panel-acp" || r.Provider == "factory-acp" {
			r.Provider = seat + "-acp"
		}
		// Leave time for a typed timeout result before Temporal's hard deadline.
		turn, cancel := context.WithTimeout(ctx, 270*time.Second)
		reply, err = run(turn, r)
		cancel()
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err != nil {
			reply = Reply{Verdict: "unavailable", Note: err.Error()}
		} else if !valid(reply.Verdict) {
			reply = Reply{Verdict: "unavailable", Note: "Invalid verdict"}
		}
		tx, err = db.BeginTx(ctx, nil)
		if err != nil {
			return result, err
		}
		defer tx.Rollback()
		r, err = load(ctx, tx, id)
		if err != nil {
			return result, err
		}
		if r.Votes[seat].Verdict != "pending" || (r.Stage != "Outdated" && fmt.Sprint(c.Input.Data["seq"]) != fmt.Sprint(r.Seq)) {
			return result, fmt.Errorf("seat already settled")
		}
	}
	r.Votes[seat] = reply
	if err = save(ctx, tx, id, r, r.Stage == "Outdated"); err != nil {
		return result, err
	}
	return question.Result{Value: reply.value()}, tx.Commit()
}
