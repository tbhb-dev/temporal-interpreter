package runtime

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/simllm"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Exercise both simulators in one test. Deliberately use an in-process driver
// and a fake REST ref update. No grants, production git remotes or live workers.
func TestSimulatedRepair(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" {
		t.Skip("requires sandboxed local harnesses")
	}
	ctx := t.Context()
	git := newFactoryRepo(t)
	head := strings.TrimSpace(git("rev-parse", "HEAD"))
	h, err := simhub.Run(simhub.Scenario{Repo: pull.Repository, RepoID: 101, Installation: 1, Steps: []simhub.Step{
		{Op: "open", Number: 7, Branch: repairBranch, SHA: head},
		{Op: "job", Number: 7, Name: "slugify", ID: 31, State: "failure"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	base := srv.URL + "/"
	gh, err := github.NewClient(github.WithHTTPClient(srv.Client()), github.WithURLs(&base, &base))
	if err != nil {
		t.Fatal(err)
	}
	owner, repo, _ := strings.Cut(pull.Repository, "/")
	pr, _, err := gh.PullRequests.Get(ctx, owner, repo, 7)
	if err != nil {
		t.Fatal(err)
	}
	ds := h.Drain()
	if len(ds) != 2 {
		t.Fatal("expected pull and job deliveries")
	}
	job, err := pull.Parse(ds[1].Event, ds[1].ID, ds[1].Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../examples/pull-events.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ir.Compile(raw, ir.Registry{})
	if err != nil {
		t.Fatal(err)
	}
	input := job.Input(pull.Snapshot{Number: pr.GetNumber(), Head: pr.GetHead().GetSHA()}, job.Job == "slugify")
	trace, err := routePull(p, PullTurn{ID: job.Owner(7), Input: input})
	if err != nil || len(trace) == 0 || trace[len(trace)-1].Call.ID != "startFix" {
		t.Fatalf("missing repair decision: %v %v", trace, err)
	}

	// The real builder and reviewers only see scripted local model endpoints.
	const source = `export function slugify(text) {
  return text.normalize("NFKD").replace(/\p{M}/gu, "").toLowerCase()
    .replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");
}`
	payload, err := json.Marshal(map[string]string{"source": source})
	if err != nil {
		t.Fatal(err)
	}
	builder := providerServer(t, []simllm.Rule{{Contains: head, Replies: []simllm.Reply{{Text: string(payload)}}}})
	out := runHarness(t, "codex", "acp", "Repair "+job.Job+" on "+head+". Return only JSON with source.\n"+acceptance, builder)
	var file struct{ Source string }
	if ir.Decode([]byte(out), &file) != nil || file.Source != source {
		t.Fatal("unexpected builder output")
	}
	for path, body := range map[string]string{"slugify.mjs": file.Source + "\n", "slugify.test.mjs": acceptance} {
		if err = os.WriteFile(filepath.Join(testRepo(), path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "--", "slugify.mjs", "slugify.test.mjs")
	patch := git("diff", "--cached", "--no-ext-diff", "--no-textconv", "--no-color")
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(patch)))
	log, passed, err := runAcceptance(ctx, head, review.Round{Patch: patch, Digest: digest})
	if err != nil || !passed {
		t.Fatal(log, err)
	}
	git("commit", "--no-gpg-sign", "-m", "simulated repair")
	commit := strings.TrimSpace(git("rev-parse", "HEAD"))
	if git("diff", "--no-ext-diff", "--no-textconv", "--no-color", head, commit) != patch {
		t.Fatal("committed patch differs from tested patch")
	}
	a := candidate{Commit: commit, Digest: digest, Passed: passed, Votes: map[string]review.Reply{}}
	detail := " against " + head + ". Return JSON with verdict and note.\n" + log + patch
	for _, seat := range []string{"claude", "agy"} {
		text, confirmed := scriptedReview(t, seat, commit, detail, `{"verdict":"approve","note":"fixture"}`, "")
		if seat == "agy" && !confirmed {
			t.Fatal("unconfirmed Gemini verdict")
		}
		vote, err := attributedReply(text, "fixture-"+seat)
		if err != nil {
			t.Fatal(err)
		}
		a.Votes[seat] = vote
	}
	if !a.ready() {
		t.Fatal("incomplete candidate")
	}
	t.Logf("startFix at %s, %s, two scripted ACP approvals on %s", head, strings.TrimSpace(log), commit)

	apply := func(s simhub.Step) {
		t.Helper()
		if err := h.Apply(s); err != nil {
			t.Fatal(err)
		}
	}
	apply(simhub.Step{Op: "hold"})
	apply(simhub.Step{Op: "fault", Method: "PATCH", Fault: "lost-ack"})
	ref := "heads/" + repairBranch
	if _, _, err = gh.Git.UpdateRef(ctx, owner, repo, ref, github.UpdateRef{SHA: commit}); err == nil {
		t.Fatal("expected lost acknowledgement")
	}
	// Never repeat the write on error. A stale read is inconclusive. Only
	// compare the exact remote ref against the already reviewed commit.
	observe := func() string {
		t.Helper()
		r, _, err := gh.Git.GetRef(ctx, owner, repo, ref)
		if err != nil || r.GetRef() != "refs/"+ref {
			t.Fatal("unexpected ref", r, err)
		}
		return r.GetObject().GetSHA()
	}
	if observe() != head {
		t.Fatal("expected stale read")
	}
	apply(simhub.Step{Op: "sync"})
	if observe() != commit {
		t.Fatal("publication not confirmed")
	}
	deliveries := h.Drain()
	if len(deliveries) != 1 {
		t.Fatalf("%d publication deliveries", len(deliveries))
	}
	pushed, err := pull.Parse(deliveries[0].Event, deliveries[0].ID, deliveries[0].Body)
	if err != nil || pushed.Kind != "Pushed" || pushed.SHA != commit {
		t.Fatal(pushed, err)
	}
	writes := 0
	for _, call := range h.Snapshot().Calls {
		if call.Method != "GET" {
			writes++
			if call.Fault != "lost-ack" || !call.Committed || call.Status != 0 {
				t.Fatal(call)
			}
		}
	}
	if writes != 1 {
		t.Fatal("write count", writes)
	}
	t.Log("one committed write, stale read, exact ref confirmed after sync, one push event")
}
