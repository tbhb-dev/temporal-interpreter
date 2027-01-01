package main

import (
	"database/sql"
	"testing"
	"time"
)

// Two deliveries of the same logical read both miss the receipt. Stage
// their claims before either inserts the unique result for that read.
func TestQueueReceipt(t *testing.T) {
	for _, tc := range []struct {
		mode              string
		reverse, rollback bool
		winner, left      string
	}{
		{"first-commit", false, false, "A", ""},
		{"second-commit", true, false, "B", ""},
		{"first-rollback-loser", false, true, "A", "B"},
		{"second-rollback-loser", true, true, "B", "A"},
		{"claim-first-commit", false, false, "A", "B"},
		{"claim-first-rollback", false, true, "A", "B"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			l.exec(`CREATE TABLE replies(pos integer PRIMARY KEY,reply text NOT NULL);
 INSERT INTO replies VALUES(1,'A'),(2,'B');
 CREATE TABLE receipts(request text PRIMARY KEY,reply text);`)
			begin := func() *sql.Tx {
				tx, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
				must(err)
				t.Cleanup(func() { tx.Rollback() })
				var seen bool
				must(tx.QueryRowContext(l.ctx, "SELECT EXISTS(SELECT FROM receipts WHERE request='R')").Scan(&seen))
				if seen {
					t.Fatal("unexpected receipt")
				}
				return tx
			}
			a, b := begin(), begin()
			take := func(tx *sql.Tx) string {
				var reply string
				must(tx.QueryRowContext(l.ctx, `DELETE FROM replies WHERE pos=(
 SELECT pos FROM replies ORDER BY pos LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING reply`).Scan(&reply))
				return reply
			}
			if tc.mode == "claim-first-commit" || tc.mode == "claim-first-rollback" {
				const reserve = "INSERT INTO receipts(request) VALUES('R') ON CONFLICT DO NOTHING RETURNING request"
				var request string
				must(a.QueryRowContext(l.ctx, reserve).Scan(&request))
				const fill = "UPDATE receipts SET reply=$1 WHERE request='R'"
				_, err := a.ExecContext(l.ctx, fill, take(a))
				must(err)
				var pid int
				must(b.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
				done := make(chan error, 1)
				go func() {
					var key string
					done <- b.QueryRowContext(l.ctx, reserve).Scan(&key)
				}()
				for {
					var blocked bool
					must(a.QueryRowContext(l.ctx, "SELECT pg_backend_pid()=ANY(pg_blocking_pids($1))", pid).Scan(&blocked))
					if blocked {
						break
					}
					select {
					case err := <-done:
						t.Fatalf("claim did not wait: %v", err)
					case <-time.After(10 * time.Millisecond):
					}
				}
				if tc.rollback {
					must(a.Rollback())
					must(<-done)
					_, err = b.ExecContext(l.ctx, fill, take(b))
					must(err)
				} else {
					must(a.Commit())
					if err := <-done; err != sql.ErrNoRows {
						t.Fatal("duplicate claim", err)
					}
				}
				must(b.Commit())
			} else {
				first, second := take(a), take(b)
				if first != "A" || second != "B" {
					t.Fatal(first, second)
				}
				if tc.reverse {
					a, b = b, a
					first, second = second, first
				}
				_, err := a.ExecContext(l.ctx, "INSERT INTO receipts VALUES('R',$1)", first)
				must(err)
				must(a.Commit())
				res, err := b.ExecContext(l.ctx, "INSERT INTO receipts VALUES('R',$1) ON CONFLICT DO NOTHING", second)
				must(err)
				n, err := res.RowsAffected()
				must(err)
				if n != 0 {
					t.Fatal(n)
				}
				if tc.rollback {
					must(b.Rollback())
				} else {
					must(b.Commit())
				}
			}
			var winner, left string
			must(l.DB.QueryRowContext(l.ctx, `SELECT reply,(SELECT coalesce(string_agg(reply,'' ORDER BY pos),'') FROM replies)
 FROM receipts WHERE request='R'`).Scan(&winner, &left))
			t.Logf("receipt=%s remaining=%q", winner, left)
			if winner != tc.winner || left != tc.left {
				t.Fatal(winner, left)
			}
		})
	}
}
