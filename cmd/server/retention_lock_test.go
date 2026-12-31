package main

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// The candidate is past grace. A mark is a simulated deletion decision,
// never an object operation. Separate rows model writers sharing a digest.
func TestRetentionLock(t *testing.T) {
	l := newLab(t)
	l.exec(`CREATE TABLE fixture_object(id text PRIMARY KEY,epoch int DEFAULT 0,marked boolean DEFAULT false);
 CREATE TABLE fixture_reader(id text REFERENCES fixture_object,consumer text,PRIMARY KEY(id,consumer))`)
	for _, tc := range []struct {
		name                                  string
		repeatable, split, epoch, mark, abort bool
	}{
		{"single-statement", false, false, false, true, false},
		{"lock-then-check", false, true, false, false, false},
		{"old-snapshot", true, true, false, true, false},
		{"compare-epoch", false, false, true, false, false},
		{"epoch-abort", true, false, true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l.exec("INSERT INTO fixture_object(id) VALUES($1)", tc.name)
			writer, err := l.DB.BeginTx(l.ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer writer.Rollback()
			var pid int
			if err := writer.QueryRowContext(l.ctx, "SELECT pg_backend_pid() FROM fixture_object WHERE id=$1 FOR UPDATE", tc.name).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			if _, err := writer.ExecContext(l.ctx, "INSERT INTO fixture_reader VALUES($1,'late')", tc.name); err != nil {
				t.Fatal(err)
			}
			if tc.epoch {
				if _, err := writer.ExecContext(l.ctx, "UPDATE fixture_object SET epoch=epoch+1 WHERE id=$1", tc.name); err != nil {
					t.Fatal(err)
				}
			}
			isolation := sql.LevelReadCommitted
			if tc.repeatable {
				isolation = sql.LevelRepeatableRead
			}
			collector, err := l.DB.BeginTx(l.ctx, &sql.TxOptions{Isolation: isolation})
			if err != nil {
				t.Fatal(err)
			}
			defer collector.Rollback()
			done := make(chan error, 1)
			go func() {
				if tc.split {
					if _, err := collector.ExecContext(l.ctx, "SELECT id FROM fixture_object WHERE id=$1 FOR UPDATE", tc.name); err != nil {
						done <- err
						return
					}
				}
				_, err := collector.ExecContext(l.ctx, `UPDATE fixture_object SET marked=true
 WHERE id=$1 AND epoch=0 AND NOT EXISTS (SELECT FROM fixture_reader WHERE id=$1)`, tc.name)
				done <- err
			}()
			waitForBlockedWriter(t, l.ctx, writer, pid)
			if err := writer.Commit(); err != nil {
				t.Fatal(err)
			}
			err = <-done
			var pg *pgconn.PgError
			if tc.abort {
				if !errors.As(err, &pg) || pg.Code != "40001" {
					t.Fatalf("expected serialization failure: %v", err)
				}
				if err := collector.Rollback(); err != nil {
					t.Fatal(err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if err := collector.Commit(); err != nil {
					t.Fatal(err)
				}
			}
			var marked bool
			var count int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT marked,(SELECT count(*) FROM fixture_reader WHERE id=$1) FROM fixture_object WHERE id=$1", tc.name).Scan(&marked, &count); err != nil {
				t.Fatal(err)
			}
			t.Logf("consumers=%d marked=%t serializationFailure=%t", count, marked, pg != nil)
			if marked != tc.mark || count != 1 {
				t.Fatal("unexpected retention outcome")
			}
		})
	}
	// Reverse the order. The FK checks existence but need not re-evaluate
	// an earlier observation of marked=false after waiting on the row lock.
	for _, tc := range []struct {
		name string
		lock bool
		want int
	}{
		{"fk-only", false, 1}, {"lock-before-register", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l.exec("INSERT INTO fixture_object(id) VALUES($1)", tc.name)
			collector, err := l.DB.BeginTx(l.ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer collector.Rollback()
			var pid int
			if err := collector.QueryRowContext(l.ctx, "SELECT pg_backend_pid() FROM fixture_object WHERE id=$1 FOR UPDATE", tc.name).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			if _, err := collector.ExecContext(l.ctx, "UPDATE fixture_object SET marked=true WHERE id=$1", tc.name); err != nil {
				t.Fatal(err)
			}
			q := "INSERT INTO fixture_reader SELECT id,'late' FROM fixture_object WHERE id=$1 AND NOT marked"
			if tc.lock {
				q += " FOR UPDATE"
			}
			done := make(chan error, 1)
			go func() { _, err := l.DB.ExecContext(l.ctx, q, tc.name); done <- err }()
			waitForBlockedWriter(t, l.ctx, collector, pid)
			if err := collector.Commit(); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			var count int
			if err := l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM fixture_reader WHERE id=$1", tc.name).Scan(&count); err != nil {
				t.Fatal(err)
			}
			t.Logf("marked first, consumers=%d", count)
			if count != tc.want {
				t.Fatal("unexpected registration")
			}
		})
	}
}
