package runtime

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

func TestACPAttribution(t *testing.T) {
	const transcript = `{"id":1,"result":{"agentInfo":{"name":"codex","version":"0.120.1"}}}
{"id":2,"result":{"sessionId":"private-session","configOptions":[{"id":"model","currentValue":"default"}]}}
{"method":"session/update","params":{"sessionId":"private-session","update":{"sessionUpdate":"agent_message_chunk","content":{"text":"text"}}}}
{"id":3,"result":{"stopReason":"end_turn","_meta":{"quota":{"model_usage":[{"model":"claude-opus-5"}]}}}}
`
	id := identity.Start("claude-acp")
	var sent bytes.Buffer
	answer, err := acp(&sent, strings.NewReader(transcript), "/tmp", "prompt", true, &id, func(string) {}, func() string { return "" })
	raw, _ := json.Marshal(id)
	if err != nil || answer != "text" || id.Harness != "claude-code" || id.Model != "anthropic:claude-opus-5" || id.Trailer() == "" || strings.Contains(string(raw), "private-session") {
		t.Fatal(answer, err, string(raw))
	}
	mixed := strings.Replace(transcript, `"private-session","update"`, `"other","update"`, 1)
	if _, err = acp(&sent, strings.NewReader(mixed), "/tmp", "prompt", true, &id, func(string) { t.Error("foreign chunk") }, func() string { return "" }); err == nil {
		t.Fatal("mixed sessions")
	}
	if _, err = attributedReply(`{"verdict":"approve","note":"ok","agentRun":"forged"}`, id.Run); err == nil {
		t.Fatal("model supplied identity")
	}
}

func TestDeliveryAttribution(t *testing.T) {
	if os.Getenv("PULL_INTEGRATION") != "1" {
		t.Skip("requires Compose PostgreSQL")
	}
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`CREATE TEMP TABLE agent_sessions(launch text PRIMARY KEY,run_id text,node text,operation text,subject text,attribution jsonb,trailer text)`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	d := Delivery{store: &Store{DB: db}, run: "pull", head: "base"}
	record := func(provider, model, seat, op, subject string) identity.AgentIdentity {
		id := identity.Start(provider)
		id.Open(seat, "", []identity.Option{{ID: "model", CurrentValue: model}})
		if err := d.store.recordSession(ctx, Task{RunID: d.run, Call: engine.Invocation{ID: seat}}, op, subject, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	b := record("codex-acp", "gpt-6", "fix", "FixPatch", d.head)
	c := record("claude-acp", "claude-one", "claude", "ReviewPatch", "diff")
	a := record("agy-acp", "gemini-one", "agy", "ReviewPatch", "diff")
	dir := t.TempDir()
	t.Setenv("TEST_REPO", dir)
	if _, err = gitText(ctx, dir, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	commit := func(trailer string) string {
		_, err := gitText(ctx, dir, "-c", "user.name=Fixture", "-c", "user.email=test@example.org", "commit", "--allow-empty", "--no-gpg-sign", "-m", "test: attribution", "-m", trailer)
		if err != nil {
			t.Fatal(err)
		}
		sha, err := gitText(ctx, dir, "rev-parse", "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(sha)
	}
	good := candidate{AgentRun: b.Run, Commit: commit(b.Trailer()), Digest: "diff", Votes: map[string]review.Reply{"agy": {AgentRun: a.Run}, "claude": {AgentRun: c.Run}}}
	if err = d.verifyIdentities(ctx, good); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"head", "digest", "workflow", "trailer"} {
		bad, delivery := good, d
		switch field {
		case "head":
			delivery.head = "other"
		case "digest":
			bad.Digest = "other"
		case "workflow":
			delivery.run = "other"
		case "trailer":
			bad.Commit = commit(c.Trailer())
		}
		if delivery.verifyIdentities(ctx, bad) == nil {
			t.Fatal("accepted wrong", field)
		}
	}
}
