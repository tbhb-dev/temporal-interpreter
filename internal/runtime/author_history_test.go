package runtime

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Compare the current delivery check with a hypothetical host record for
// every commit in the reviewed range. Trailers alone cannot supply that map.
func TestAuthorHistory(t *testing.T) {
	if os.Getenv("PULL_INTEGRATION") != "1" {
		t.Skip("requires local PostgreSQL")
	}
	db, err := sql.Open("pgx", "postgres://postgres:interpreter@127.0.0.1:55432/interpreter?sslmode=disable&search_path=pg_temp")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	_, err = db.Exec("CREATE TEMP TABLE agent_sessions(launch text PRIMARY KEY,run_id text,node text,operation text,subject text,attribution jsonb,trailer text)")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, want string }{
		{"independent", "eligible"}, {"same-provider", "overlap"}, {"same-session", "overlap"},
		{"cross-harness", "overlap"}, {"unrecorded", "unknown"}, {"copied-trailer", "unverified"},
		{"replaced", "overlap"}, {"outside-range", "eligible"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := t.Context()
			git := newFactoryRepo(t)
			head := func() string { return strings.TrimSpace(git("rev-parse", "HEAD")) }
			base := head()
			commit := func(file, body, trailer string) string {
				if err := os.WriteFile(filepath.Join(testRepo(), file), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
				git("add", file)
				git("commit", "--no-gpg-sign", "-m", "fixture", "-m", trailer)
				return head()
			}
			d := Delivery{store: &Store{DB: db}, run: test.name}
			record := func(harness, model, session, node, op, subject string) identity.AgentIdentity {
				id := identity.Start(harness)
				id.Open(session, "", []identity.Option{{ID: "model", CurrentValue: model}})
				if err := d.store.recordSession(ctx, Task{RunID: d.run, Call: engine.Invocation{ID: node}}, op, subject, id); err != nil {
					t.Fatal(err)
				}
				return id
			}
			harness, model, session := "codex-acp", "gpt-6", "earlier"
			switch test.name {
			case "same-provider", "outside-range", "replaced":
				harness, model = "claude-acp", "claude-earlier"
			case "cross-harness":
				model = "gemini-earlier"
			case "same-session":
				session = "claude-review"
			}
			prior := record(harness, model, session, "fix", "FixPatch", base)
			trailer := prior.Trailer()
			if test.name == "copied-trailer" {
				trailer = record("codex-acp", "gpt-6", "other", "fix", "FixPatch", base).Trailer()
			}
			d.head = commit("first", "earlier", trailer)
			builder := record("codex-acp", "gpt-6", "builder", "fix", "FixPatch", d.head)
			file := "second"
			if test.name == "replaced" {
				file = "first"
			}
			tip := commit(file, "tip", builder.Trailer())
			if test.name == "outside-range" {
				base = d.head
			}
			digest := fmt.Sprintf("%x", sha256.Sum256([]byte(git("diff", base, tip))))
			claude := record("claude-acp", "claude-one", "claude-review", "claude", "ReviewPatch", digest)
			agy := record("agy-acp", "gemini-one", "agy-review", "agy", "ReviewPatch", digest)
			a := candidate{AgentRun: builder.Run, Commit: tip, Digest: digest, Votes: map[string]review.Reply{"claude": {AgentRun: claude.Run}, "agy": {AgentRun: agy.Run}}}
			if err := d.verifyIdentities(ctx, a); err != nil {
				t.Fatal("tip check", err)
			}
			authors := map[string]string{tip: builder.Run, d.head: prior.Run}
			if test.name == "unrecorded" {
				delete(authors, d.head)
			}
			result := "eligible"
			commits := strings.Fields(git("rev-list", base+".."+tip))
			for _, sha := range commits {
				launch, ok := authors[sha]
				if !ok {
					result = "unknown"
					break
				}
				parent := strings.TrimSpace(git("rev-parse", sha+"^"))
				author, err := d.attribution(ctx, launch, "fix", "FixPatch", parent)
				if err != nil {
					t.Fatal(err)
				}
				actual := strings.TrimSpace(git("show", "-s", "--format=%(trailers:key=Generated-by)", sha))
				if actual != author.Trailer() {
					result = "unverified"
					break
				}
				if !identity.Independent(author, claude, agy) {
					result = "overlap"
					break
				}
			}
			if result != test.want {
				t.Fatal(result, commits)
			}
			t.Logf("tip=eligible commits=%d range=%s", len(commits), result)
		})
	}
}
