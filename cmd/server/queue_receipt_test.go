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
			seedQueue(l)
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
				waitForQueueLock(t, l, a, pid, done)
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

// Distinct requests never contend on the receipt key. Which one can return
// a result while the earlier deletion is still reversible?
func TestQueueHead(t *testing.T) {
	for _, mode := range []string{"skip", "wait"} {
		for _, commit := range []bool{true, false} {
			t.Run(mode+map[bool]string{true: "-commit", false: "-rollback"}[commit], func(t *testing.T) {
				l := newLab(t)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				seedQueue(l)
				reserve := func(key string) *sql.Tx {
					tx, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
					must(err)
					t.Cleanup(func() { tx.Rollback() })
					_, err = tx.ExecContext(l.ctx, "INSERT INTO receipts(request) VALUES($1)", key)
					must(err)
					return tx
				}
				a, b := reserve("R1"), reserve("R2")
				take := func(tx *sql.Tx, key string) error {
					lock := "FOR UPDATE"
					if mode == "skip" {
						lock += " SKIP LOCKED"
					}
					var item string
					if err := tx.QueryRowContext(l.ctx, "DELETE FROM replies WHERE pos=(SELECT pos FROM replies ORDER BY pos LIMIT 1 "+lock+") RETURNING reply").Scan(&item); err != nil {
						return err
					}
					_, err := tx.ExecContext(l.ctx, "UPDATE receipts SET reply=$1 WHERE request=$2", item, key)
					return err
				}
				must(take(a, "R1"))
				var pid int
				must(b.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
				done := make(chan error, 1)
				go func() { done <- take(b, "R2") }()
				if mode == "skip" {
					must(<-done)
					must(b.Commit())
				} else {
					waitForQueueLock(t, l, a, pid, done)
				}
				if commit {
					must(a.Commit())
				} else {
					must(a.Rollback())
				}
				if mode == "wait" {
					must(<-done)
					must(b.Commit())
				}
				var results, left string
				must(l.DB.QueryRowContext(l.ctx, `SELECT string_agg(request||'='||reply,',' ORDER BY request),
 (SELECT coalesce(string_agg(reply,'' ORDER BY pos),'') FROM replies) FROM receipts`).Scan(&results, &left))
				want, remaining := "R1=A,R2=B", ""
				if !commit {
					want, remaining = "R2=B", "A"
					if mode == "wait" {
						want, remaining = "R2=A", "B"
					}
				}
				t.Logf("receipts=%s left=%q", results, left)
				if results != want || left != remaining {
					t.Fatal(results, left)
				}
			})
		}
	}
}

func seedQueue(l *lab) {
	l.exec(`CREATE TABLE replies(pos integer PRIMARY KEY,reply text NOT NULL);
 INSERT INTO replies VALUES(1,'A'),(2,'B');
 CREATE TABLE receipts(request text PRIMARY KEY,reply text);`)
}

func waitForQueueLock(t *testing.T, l *lab, a *sql.Tx, pid int, done <-chan error) {
	t.Helper()
	for {
		var blocked bool
		if err := a.QueryRowContext(l.ctx, "SELECT pg_backend_pid()=ANY(pg_blocking_pids($1))", pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("queue operation did not wait: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Waiting for a producer and observing its insert are separate checks.
func TestQueueVisibility(t *testing.T) {
	for _, tc := range []struct {
		mode      string
		isolation sql.IsolationLevel
		split     bool
		want      string
	}{
		{"combined", sql.LevelReadCommitted, false, "B"},
		{"separate", sql.LevelReadCommitted, true, "A"},
		{"repeatable", sql.LevelRepeatableRead, true, "B"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			l := newLab(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			l.exec(`CREATE TABLE gate(id int PRIMARY KEY);
 INSERT INTO gate VALUES(1);
 CREATE TABLE replies(pos integer PRIMARY KEY,reply text NOT NULL);
 INSERT INTO replies VALUES(2,'B')`)
			producer, err := l.DB.BeginTx(l.ctx, nil)
			must(err)
			defer producer.Rollback()
			const lock = "SELECT id FROM gate FOR UPDATE"
			var id int
			must(producer.QueryRowContext(l.ctx, lock).Scan(&id))
			_, err = producer.ExecContext(l.ctx, "INSERT INTO replies VALUES(1,'A')")
			must(err)
			reader, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: tc.isolation})
			must(err)
			defer reader.Rollback()
			var pid int
			must(reader.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
			var first string
			done := make(chan error, 1)
			go func() {
				query := "SELECT reply FROM replies WHERE pos >= (" + lock + ") ORDER BY pos LIMIT 1 FOR UPDATE"
				if tc.split {
					var lower int
					if err := reader.QueryRowContext(l.ctx, lock).Scan(&lower); err != nil {
						done <- err
						return
					}
					done <- reader.QueryRowContext(l.ctx, "SELECT reply FROM replies WHERE pos >= $1 ORDER BY pos LIMIT 1 FOR UPDATE", lower).Scan(&first)
					return
				}
				done <- reader.QueryRowContext(l.ctx, query).Scan(&first)
			}()
			waitForQueueLock(t, l, producer, pid, done)
			must(producer.Commit())
			must(<-done)
			var again, fresh string
			const head = "SELECT reply FROM replies ORDER BY pos LIMIT 1"
			must(reader.QueryRowContext(l.ctx, head).Scan(&again))
			must(reader.Commit())
			must(l.DB.QueryRowContext(l.ctx, head).Scan(&fresh))
			t.Logf("first=%s same transaction=%s fresh=%s", first, again, fresh)
			if first != tc.want || again != map[bool]string{true: "B", false: "A"}[tc.isolation == sql.LevelRepeatableRead] || fresh != "A" {
				t.Fatal(first, again, fresh)
			}
		})
	}
}

// The first delivery has consumed X's reply but its receipt is uncommitted.
// Can the contender identify an exact retry or a changed stream in one query?
func TestQueueConflict(t *testing.T) {
	for _, mode := range []string{"combined", "reread", "update", "rollback"} {
		for _, stream := range []string{"X", "Y"} {
			t.Run(mode+"/"+stream, func(t *testing.T) {
				l := newLab(t)
				must := func(err error) {
					t.Helper()
					if err != nil {
						t.Fatal(err)
					}
				}
				l.exec(`CREATE TABLE streams(name text PRIMARY KEY,item text);
 INSERT INTO streams VALUES('X','A'),('Y','B');
 CREATE TABLE receipts(request text PRIMARY KEY,stream text,reply text)`)
				begin := func() *sql.Tx {
					tx, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
					must(err)
					t.Cleanup(func() { tx.Rollback() })
					return tx
				}
				fill := func(tx *sql.Tx) {
					var reply string
					must(tx.QueryRowContext(l.ctx, `WITH taken AS (
 DELETE FROM streams WHERE name=(SELECT stream FROM receipts WHERE request='R') RETURNING item
) UPDATE receipts SET reply=(SELECT item FROM taken) WHERE request='R' RETURNING reply`).Scan(&reply))
				}
				a, b := begin(), begin()
				_, err := a.ExecContext(l.ctx, "INSERT INTO receipts(request,stream) VALUES('R','X')")
				must(err)
				fill(a)
				var original string
				must(a.QueryRowContext(l.ctx, "SELECT xmin::text FROM receipts").Scan(&original))
				var pid int
				must(b.QueryRowContext(l.ctx, "SELECT pg_backend_pid()").Scan(&pid))
				const insert = "INSERT INTO receipts(request,stream) VALUES('R',$1)"
				const read = "SELECT stream,reply FROM receipts WHERE request='R'"
				query := "WITH claim AS (" + insert + " ON CONFLICT DO NOTHING RETURNING stream,reply) SELECT * FROM claim UNION ALL " + read
				if mode == "update" {
					query = insert + " ON CONFLICT(request) DO UPDATE SET stream=receipts.stream RETURNING stream,reply"
				}
				var actual string
				var reply sql.NullString
				done := make(chan error, 1)
				go func() { done <- b.QueryRowContext(l.ctx, query, stream).Scan(&actual, &reply) }()
				waitForQueueLock(t, l, a, pid, done)
				if mode == "rollback" {
					must(a.Rollback())
				} else {
					must(a.Commit())
				}
				err = <-done
				outcome := "empty"
				if mode == "combined" || mode == "reread" {
					if err != sql.ErrNoRows {
						t.Fatal(err, actual, reply)
					}
					if mode == "reread" {
						err = b.QueryRowContext(l.ctx, read).Scan(&actual, &reply)
					}
				}
				if mode != "combined" {
					must(err)
					if mode == "rollback" {
						if actual != stream || reply.Valid {
							t.Fatal(actual, reply)
						}
						fill(b)
						outcome = "fresh"
					} else {
						if actual != "X" || reply.String != "A" {
							t.Fatal(actual, reply)
						}
						outcome = "duplicate"
						if actual != stream {
							outcome = "conflict"
						}
					}
				}
				must(b.Commit())
				var stored, left, xmin string
				must(l.DB.QueryRowContext(l.ctx, "SELECT stream||reply,(SELECT item FROM streams),xmin::text FROM receipts").Scan(&stored, &left, &xmin))
				t.Logf("result=%s receipt=%s remaining=%s rewritten=%t", outcome, stored, left, xmin != original)
				want, remaining := "XA", "B"
				if mode == "rollback" && stream == "Y" {
					want, remaining = "YB", "A"
				}
				if stored != want || left != remaining || (xmin != original) != (mode == "update" || mode == "rollback") {
					t.Fatal(stored, left, xmin)
				}
			})
		}
	}
}
