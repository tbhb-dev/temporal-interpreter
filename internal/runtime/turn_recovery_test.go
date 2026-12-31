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
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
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
	testTurnCrash(t, "Judge")
}

func TestFactoryAndPanelCrashRecovery(t *testing.T) {
	for _, op := range []string{"PanelVote", "ReviewPatch", "BuildPatch", "FixPatch"} {
		t.Run(op, func(t *testing.T) { testTurnCrash(t, op) })
	}
}

func turnFixture(t *testing.T, op string) review.Record {
	t.Helper()
	input := ir.Value{Tag: "Subject", Data: map[string]any{"subject": "durability", "version": 7, "maker": "builder"}}
	if op == "PanelVote" {
		input.Tag = "PanelSubject"
		input.Data["policy"] = "unanimous"
	} else if op != "Judge" {
		input = ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}
	}
	r, err := review.New(input, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if op == "Judge" {
		if err = r.Apply("ChooseReviewer", review.Reply{}, 0); err != nil {
			t.Fatal(err)
		}
	}
	if r.Factory != nil {
		if err = r.ApplyPatch("FetchIssue", review.Evidence{Title: "fixture"}, nil); err != nil {
			t.Fatal(err)
		}
		if op != "BuildPatch" {
			a := review.Evidence{Round: review.Round{Patch: "first", Digest: "d1", Source: "fixture", Tests: "checked", Passed: op == "ReviewPatch"}}
			for _, step := range []string{"BuildPatch", "TestPatch"} {
				if err = r.ApplyPatch(step, a, nil); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	return r
}

func testTurnCrash(t *testing.T, op string) {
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
	r := turnFixture(t, op)
	c := ir.Call{Token: "op-1", Activity: op, Invocation: engine.Invocation{ID: "claude", Input: r.Snapshot()}}
	if child {
		stage := os.Getenv("DURABILITY_TURN_FAULT")
		prompt := func() string {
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
			return value
		}
		_, err = review.Execute(ctx, db, stage, c, func(context.Context, review.Record) (review.Reply, error) {
			return review.Reply{Verdict: prompt()}, nil
		}, func(context.Context, review.Record) (review.Evidence, error) {
			return review.Evidence{Round: review.Round{Patch: prompt(), Digest: "d2", Source: "fixture"}}, nil
		})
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
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$")
		cmd.Env = append(os.Environ(), "DURABILITY_TURN_CHILD="+schema, "DURABILITY_TURN_FAULT="+stage)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 72 {
			t.Fatalf("%s: %v %s", stage, err, out)
		}
		recoverTurn := func() question.Result {
			result, err := review.Execute(ctx, db, stage, c, func(context.Context, review.Record) (review.Reply, error) {
				t.Fatal("redelivery started another prompt")
				return review.Reply{}, nil
			}, func(context.Context, review.Record) (review.Evidence, error) {
				t.Fatal("redelivery started another builder")
				return review.Evidence{}, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			return result
		}
		result := recoverTurn()
		if again := recoverTurn(); again.Superseded != result.Superseded || again.Value.Data["verdict"] != result.Value.Data["verdict"] || again.Value.Data["stage"] != result.Value.Data["stage"] {
			t.Fatal("unstable redelivery", result, again)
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
		if prompts != expected {
			t.Fatal(stage, prompts)
		}
		committed := stage == "committed"
		switch op {
		case "Judge":
			if escalated == committed || result.Superseded != escalated || committed && result.Value.Data["verdict"] != "approve" {
				t.Fatal(stage, escalated, result)
			}
		case "BuildPatch", "FixPatch":
			if committed && (result.Value.Data["stage"] != "Testing" || result.Value.Data["digest"] != "d2") || !committed && result.Value.Data["stage"] != "Asking" {
				t.Fatal(stage, result)
			}
		case "PanelVote", "ReviewPatch":
			want := "unavailable"
			if committed {
				want = "approve"
			}
			if result.Value.Data["verdict"] != want {
				t.Fatal(stage, result)
			}
		}
		t.Log(stage, prompts, result.Value.Data["stage"], result.Value.Data["verdict"], escalated)
	}
}
