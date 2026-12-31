package runtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Count at the ACP prompt boundary, outside the worker's transaction.
// The only receiver is this local transcript fixture.
type promptCounter struct {
	db    *sql.DB
	stage string
}

func (p promptCounter) Write(data []byte) (int, error) {
	var req struct{ Method string }
	if err := json.Unmarshal(data, &req); err != nil {
		return 0, err
	}
	if req.Method == "session/prompt" {
		if _, err := p.db.Exec("INSERT INTO prompts VALUES ($1)", p.stage); err != nil {
			return 0, err
		}
		if p.stage == "accepted" {
			os.Exit(72)
		}
	}
	return len(data), nil
}

func TestJudgeCrashRecovery(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("requires local PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	schema := os.Getenv("DURABILITY_TURN_CHILD")
	child := schema != ""
	if child && !regexp.MustCompile("^turn[0-9]+$").MatchString(schema) {
		t.Fatal("invalid fixture schema")
	}
	if !child {
		schema = fmt.Sprintf("turn%d", time.Now().UnixNano())
	}
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable&search_path="+schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r, err := review.New(ir.Value{Tag: "Subject", Data: map[string]any{"subject": "durability", "version": 7, "maker": "builder"}}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Apply("ChooseReviewer", review.Reply{}, 0); err != nil {
		t.Fatal(err)
	}
	c := ir.Call{Token: "op-1", Activity: "Judge", Invocation: engine.Invocation{Input: r.Snapshot()}}
	if child {
		stage := os.Getenv("DURABILITY_TURN_FAULT")
		_, err = review.Execute(ctx, db, stage, c, func(_ context.Context, _ review.Record) (review.Reply, error) {
			if stage == "reserved" {
				os.Exit(72)
			}
			const transcript = `{"id":1,"result":{"protocolVersion":1}}
{"id":2,"result":{"sessionId":"fixture"}}
{"method":"session/update","params":{"sessionId":"fixture","update":{"sessionUpdate":"agent_message_chunk","content":{"text":"approve"}}}}
{"id":3,"result":{"stopReason":"end_turn"}}
`
			var agent identity.AgentIdentity
			value, err := acp(promptCounter{db, stage}, strings.NewReader(transcript), "/fixture", "judge", false, &agent, func(string) {}, func() string { return "" })
			if err != nil {
				t.Fatal(err)
			}
			if stage == "output" {
				os.Exit(72)
			}
			return review.Reply{Verdict: value}, nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if stage == "committed" {
			os.Exit(72)
		}
		t.Fatal("expected a crash")
	}
	if _, err = db.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP SCHEMA " + schema + " CASCADE")
	if err = goose.Up(db, "../../migrations"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE prompts (stage text); INSERT INTO revisions(id,name,definition) VALUES('review','review','{}')`); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"reserved", "accepted", "output", "committed"} {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO runs(id,revision,input) VALUES($1,'review','{}')", stage); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec("INSERT INTO reviews(run_id,state) VALUES($1,$2)", stage, raw); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestJudgeCrashRecovery$")
		cmd.Env = append(os.Environ(), "DURABILITY_TURN_CHILD="+schema, "DURABILITY_TURN_FAULT="+stage)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 72 {
			t.Fatalf("%s: %v %s", stage, err, out)
		}
		result, err := review.Execute(ctx, db, stage, c, func(context.Context, review.Record) (review.Reply, error) {
			t.Fatal("redelivery started another prompt")
			return review.Reply{}, nil
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		var prompts int
		var escalated bool
		if err = db.QueryRow(`SELECT (SELECT count(*) FROM prompts WHERE stage=$1), EXISTS(SELECT FROM reviews r JOIN questions q ON q.run_id=r.question_id WHERE r.run_id=$1 AND r.state->>'stage'='Asking')`, stage).Scan(&prompts, &escalated); err != nil {
			t.Fatal(err)
		}
		expected := 1
		if stage == "reserved" {
			expected = 0
		}
		if prompts != expected || escalated != (stage != "committed") || result.Superseded != escalated || !escalated && result.Value.Data["verdict"] != "approve" {
			t.Fatal(stage, prompts, escalated, result)
		}
		t.Log(stage, prompts, escalated)
	}
}
