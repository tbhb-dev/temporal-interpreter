package pull

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Fan out the same delivery to every associated pull. Only signed, normalized
// data enters the inbox. The NATS message carries a lookup key.
func Enqueue(ctx context.Context, tx *sql.Tx, revision string, seq int64, o Observation, p Snapshot, required bool) (string, error) {
	if p.Number <= 0 || !sha.MatchString(p.Head) {
		return "", fmt.Errorf("invalid pull snapshot")
	}
	id := o.Owner(p.Number)
	raw, err := json.Marshal(o.Input(p, required))
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO runs(id,revision,input) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id, revision, raw)
	if err != nil {
		return "", err
	}
	// A retry under a new delivery ID can arrive after the head changed.
	// Deduplicate before applying even the snapshot to the owner.
	var duplicate bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pull_inbox WHERE run_id=$1 AND observation_id=$2)", id, o.Key).Scan(&duplicate); err != nil {
		return "", err
	}
	if duplicate {
		return id, nil
	}
	var generation int
	err = tx.QueryRowContext(ctx, `INSERT INTO pull_owners(run_id,number,head,closed) VALUES($1,$2,$3,$4)
 ON CONFLICT(run_id) DO UPDATE SET head=excluded.head,closed=excluded.closed,
 generation=pull_owners.generation+((pull_owners.head,pull_owners.closed) IS DISTINCT FROM (excluded.head,excluded.closed))::int
 RETURNING generation`, id, p.Number, p.Head, p.Closed).Scan(&generation)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, "UPDATE pull_repairs SET status='retired' WHERE run_id=$1 AND generation<>$2 AND status<>'retired'", id, generation)
	if err != nil {
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO pull_inbox(run_id,seq,observation_id,generation,input) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, id, seq, o.Key, generation, raw)
	return id, err
}

// A successful SignalWithStart is not a receipt. Keep both kinds of unfinished
// work discoverable if the worker or the signal sender disappears.
const Pending = `SELECT run_id FROM pull_inbox WHERE disposition IS NULL
 UNION SELECT run_id FROM pull_repairs WHERE status='reserved'`
