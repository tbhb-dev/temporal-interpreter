package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/pull"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// The CLI holds the only worker on this queue. The graph cannot choose a
// repository, grant itself a budget, supply a vote or request a merge.
const repairBranch = "agent/slugify-repair"
const repairRemote = "git@github.com:" + pull.Repository + ".git"

type Delivery struct {
	store                          *Store
	repair, run, head, base, issue string
	number                         int
}
type candidate struct {
	AgentRun string                  `json:"agentRun,omitempty"`
	Commit   string                  `json:"commit"`
	Digest   string                  `json:"digest"`
	Tests    string                  `json:"tests"`
	Passed   bool                    `json:"passed"`
	Votes    map[string]review.Reply `json:"votes"`
}

func (a candidate) ready() bool {
	return a.Passed && a.Commit != "" && a.Digest != "" && a.Votes["claude"].Verdict == "approve" && a.Votes["agy"].Verdict == "approve"
}

func DeliverRepair(ctx workflow.Context, repair string) error {
	ops := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		TaskQueue: "deliver-" + repair, StartToCloseTimeout: 5 * time.Minute, ScheduleToCloseTimeout: 6 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: 1},
	})
	var d *Delivery
	var store *Store
	stop := func(reason string) error {
		return workflow.ExecuteActivity(pullContext(ctx), store.EndDelivery, repair, reason).Get(ctx, nil)
	}
	for round := 1; round <= 2; round++ {
		var a candidate
		if err := workflow.ExecuteActivity(ops, d.BuildCandidate, round).Get(ctx, &a); err != nil {
			return stop("Build or tests interrupted. Inspect the activity before authorizing more work.")
		}
		if !a.Passed {
			continue
		}
		seats := []string{"claude", "agy"}
		var votes []workflow.Future
		for _, seat := range seats {
			votes = append(votes, workflow.ExecuteActivity(ops, d.ReviewCandidate, round, seat))
		}
		a.Votes = map[string]review.Reply{}
		for i, v := range votes {
			var reply review.Reply
			if err := v.Get(ctx, &reply); err == nil {
				a.Votes[seats[i]] = reply
			}
		}
		if len(a.Votes) != 2 {
			return stop("Incomplete independent review. Check both reviewer activities.")
		}
		if a.ready() {
			if err := workflow.ExecuteActivity(ops, d.PushCandidate, round).Get(ctx, nil); err != nil {
				return stop("Publication unconfirmed. Check the remote head and recorded commit before taking action.")
			}
			return stop("")
		}
	}
	return stop("Two candidates exhausted the test or independent review budget.")
}

// A concurrent webhook may already have observed the push, CI or closure.
func (s *Store) EndDelivery(ctx context.Context, repair, reason string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var run, head string
	var gen int
	var current bool
	err = tx.QueryRowContext(ctx, `SELECT r.run_id,r.head,r.generation,NOT o.closed AND o.generation=r.generation
 FROM pull_repairs r JOIN pull_owners o USING(run_id) WHERE r.id=$1 FOR UPDATE OF o`, repair).Scan(&run, &head, &gen, &current)
	if err != nil {
		return err
	}
	status := "published"
	if reason != "" {
		status = "superseded"
		if current {
			status = "blocked"
			if err = askPull(ctx, tx, run, gen, head, reason); err != nil {
				return err
			}
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE pull_finishes SET status=$2 WHERE repair_id=$1 AND status NOT IN ('ci_success','ci_failure')`, repair, status)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func gitText(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		if ex, ok := err.(*exec.ExitError); ok && strings.Contains(string(ex.Stderr), "push to an agent/<name> branch instead") {
			return "", fmt.Errorf("push guard requires an agent/ branch")
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}

func (d *Delivery) checkPull(ctx context.Context) error {
	var pr struct {
		State      string
		Draft      bool
		Head, Base struct {
			SHA, Ref string
			Repo     struct {
				Name string `json:"full_name"`
			}
		}
	}
	raw, err := exec.CommandContext(ctx, "gh", "query", fmt.Sprintf("repos/%s/pulls/%d", pull.Repository, d.number)).Output()
	if err != nil || json.Unmarshal(raw, &pr) != nil || pr.State != "open" || !pr.Draft ||
		pr.Head.Ref != repairBranch || pr.Head.SHA != d.head || pr.Head.Repo.Name != pull.Repository ||
		pr.Base.Ref != "main" || pr.Base.SHA != d.base || pr.Base.Repo.Name != pull.Repository {
		return fmt.Errorf("expected open draft PR #%d at pinned head and base on %s in %s", d.number, repairBranch, pull.Repository)
	}
	return nil
}

func (s *Store) GrantDelivery(ctx context.Context, repair, head string) (*Delivery, error) {
	base, err := gitText(ctx, testRepo(), "rev-parse", "--verify", "HEAD^")
	if err != nil {
		return nil, err
	}
	ref, err := gitText(ctx, testRepo(), "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(ref) != head {
		return nil, fmt.Errorf("expected exact test checkout HEAD")
	}
	d := &Delivery{store: s, repair: repair, head: head, base: strings.TrimSpace(base)}
	if err = s.DB.QueryRowContext(ctx, `SELECT o.number FROM pull_repairs r JOIN pull_owners o USING(run_id)
 WHERE r.id=$1 AND r.head=$2 AND o.run_id='pull-1518658757-'||o.number::text`, repair, head).Scan(&d.number); err != nil {
		return nil, fmt.Errorf("expected test repository repair: %w", err)
	}
	if err = d.checkPull(ctx); err != nil {
		return nil, err
	}
	body, err := exec.CommandContext(ctx, "gh", "query", "repos/"+pull.Repository+"/issues/1", "--jq", ".body").Output()
	if err != nil || len(body) == 0 || len(body) > 8192 {
		return nil, fmt.Errorf("expected issue #1 with a bounded body")
	}
	d.issue = string(body)
	if err = d.claim(ctx); err != nil {
		return nil, fmt.Errorf("need an unclaimed current slugify repair: %w", err)
	}
	_ = s.NATS.Publish(pull.Subject, []byte(d.run))
	return d, nil
}

// Claim via the same column as propose-slugify so concurrent CLI calls
// cannot both spend the reservation.
func (d *Delivery) claim(ctx context.Context) error {
	return d.store.DB.QueryRowContext(ctx, `WITH claimed AS (
 UPDATE pull_repairs r SET proposal='{"status":"delivery"}'
 FROM pull_owners o WHERE o.run_id=r.run_id AND r.id=$1 AND r.head=$2 AND r.status='prepared' AND o.head=$2 AND NOT o.closed
 AND o.number=$3 AND r.generation=o.generation AND r.proposal IS NULL
 AND EXISTS (SELECT 1 FROM pull_inbox i WHERE i.repair_id=r.id AND i.reason->'data'->'job'->>'job'='slugify')
 RETURNING r.id,r.run_id)
 INSERT INTO pull_finishes(repair_id) SELECT id FROM claimed RETURNING (SELECT run_id FROM claimed)`, d.repair, d.head, d.number).Scan(&d.run)
}

// Serialize claims before each paid call, including parallel seats. Never
// infer permission to repeat a call from a missing activity completion.
func (d *Delivery) change(ctx context.Context, from, to, key string, value any) (map[string]candidate, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var data []byte
	err = d.store.DB.QueryRowContext(ctx, `UPDATE pull_finishes f SET status=$3,
 details=CASE WHEN $5::jsonb='null' THEN details ELSE jsonb_set(details,string_to_array($4,'.'),$5::jsonb) END,
 commit_sha=CASE WHEN $3='publishing' THEN details->($4::text)->>'commit' ELSE commit_sha END
 FROM pull_repairs r JOIN pull_owners o USING(run_id)
 WHERE f.repair_id=$1 AND r.id=f.repair_id AND r.status='prepared' AND r.generation=o.generation
 AND NOT o.closed AND f.status=$2
 AND ($3<>'publishing' OR details->($4::text) @> '{"passed":true,"votes":{"claude":{"verdict":"approve"},"agy":{"verdict":"approve"}}}')
 AND CASE WHEN $5::jsonb->>'verdict' IN ('approve','changes')
          THEN details #>> string_to_array($4||'.verdict','.')='started'
          ELSE $5::jsonb='null' OR details #> string_to_array($4,'.') IS NULL END
 RETURNING details`, d.repair, from, to, key, raw).Scan(&data)
	if err != nil {
		return nil, fmt.Errorf("delivery claim %s: %w", to, err)
	}
	var rounds map[string]candidate
	err = json.Unmarshal(data, &rounds)
	return rounds, err
}

func (d *Delivery) patch(ctx context.Context, a candidate) (review.Round, error) {
	patch, err := gitText(ctx, testRepo(), "diff", "--no-color", "--no-ext-diff", "--no-textconv", d.base, a.Commit, "--")
	if err != nil || len(patch) > 65536 || fmt.Sprintf("%x", sha256.Sum256([]byte(patch))) != a.Digest {
		return review.Round{}, fmt.Errorf("candidate digest mismatch")
	}
	return review.Round{Patch: patch, Digest: a.Digest, Tests: a.Tests, Passed: a.Passed, Votes: a.Votes}, nil
}

func (d *Delivery) BuildCandidate(ctx context.Context, n int) (candidate, error) {
	var a candidate
	if n < 1 || n > 2 {
		return a, fmt.Errorf("repair budget exhausted")
	}
	if err := d.checkPull(ctx); err != nil {
		return a, err
	}
	from := "queued"
	if n == 2 {
		from = "candidate1"
	}
	key := fmt.Sprint(n)
	rounds, err := d.change(ctx, from, "building"+key, key, nil)
	if err != nil {
		return a, err
	}
	r, err := review.New(ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "factory-acp")
	if err != nil {
		return a, err
	}
	r.Head = d.head
	r.Factory.Body = d.issue + "\nThe pull request failed its required slugify job because the module is missing."
	if n == 2 {
		previous, err := d.patch(ctx, rounds["1"])
		if err != nil {
			return a, err
		}
		r.Factory.Rounds = []review.Round{previous}
	}
	call := ir.Call{Activity: "FixPatch"}
	call.ID = "fix"
	ev, err := d.store.factory(d.run, call)(ctx, r)
	if err != nil {
		return a, err
	}
	a.AgentRun = ev.AgentRun
	builder, err := d.attribution(ctx, a.AgentRun, "fix", "FixPatch", d.head)
	if err != nil {
		return a, err
	}
	// Commit only the factory-generated module and host tests, then verify
	// the post-hook tree. Reviewers see the entire PR including the CI job.
	err = checkout(ctx, d.head, func(dir string) error {
		cmd := exec.CommandContext(ctx, "git", "-C", dir, "apply", "--index", "-")
		cmd.Stdin = strings.NewReader(ev.Patch)
		if err := cmd.Run(); err != nil {
			return err
		}
		tree, err := gitText(ctx, dir, "write-tree")
		if err != nil {
			return err
		}
		if _, err = gitText(ctx, dir, "commit", "-m", "feat: implement slugify with Unicode normalization and acceptance tests", "-m", builder.Trailer()); err != nil {
			return err
		}
		ref, err := gitText(ctx, dir, "rev-parse", "HEAD", "HEAD^", "HEAD^{tree}")
		ids := strings.Fields(ref)
		if err != nil || len(ids) != 3 || ids[1] != d.head || ids[2] != strings.TrimSpace(tree) {
			return fmt.Errorf("candidate changed at commit")
		}
		if err = verifyTrailer(ctx, dir, ids[0], builder); err != nil {
			return err
		}
		a.Commit = ids[0]
		_, err = gitText(ctx, dir, "update-ref", fmt.Sprintf("refs/repairs/%s/%d", d.repair, n), a.Commit)
		return err
	})
	if err != nil {
		return a, err
	}
	full, err := gitText(ctx, testRepo(), "diff", "--no-color", "--no-ext-diff", "--no-textconv", d.base, a.Commit, "--")
	if err != nil || len(full) == 0 || len(full) > 65536 {
		return a, fmt.Errorf("expected bounded PR diff")
	}
	a.Digest = fmt.Sprintf("%x", sha256.Sum256([]byte(full)))
	a.Tests, a.Passed, err = runAcceptance(ctx, d.head, ev.Round)
	if err != nil {
		return a, err
	}
	a.Votes = map[string]review.Reply{}
	_, err = d.change(ctx, "building"+key, "candidate"+key, key, a)
	return a, err
}

func (d *Delivery) ReviewCandidate(ctx context.Context, n int, seat string) (review.Reply, error) {
	if seat != "claude" && seat != "agy" {
		return review.Reply{}, fmt.Errorf("unknown reviewer")
	}
	key := fmt.Sprint(n)
	state := "candidate" + key
	path := key + ".votes." + seat
	rounds, err := d.change(ctx, state, state, path, review.Reply{Verdict: "started"})
	if err != nil {
		return review.Reply{}, err
	}
	a := rounds[key]
	if !a.Passed {
		return review.Reply{}, fmt.Errorf("tests must pass before review")
	}
	full, err := d.patch(ctx, a)
	if err != nil {
		return review.Reply{}, err
	}
	call := ir.Call{Activity: "ReviewPatch"}
	call.ID = seat
	r := review.Record{Head: d.base, Provider: seat + "-acp", Factory: &review.Factory{Body: d.issue + "\nReview the complete PR at " + a.Commit + " including its smoke test.", Rounds: []review.Round{full}}}
	reply, err := d.store.judge(d.run, call)(ctx, r)
	if err != nil {
		return review.Reply{}, err
	}
	if (reply.Verdict != "approve" && reply.Verdict != "changes") || strings.TrimSpace(reply.Note) == "" || len(reply.Note) > 4096 {
		return review.Reply{}, fmt.Errorf("invalid vote")
	}
	_, err = d.change(ctx, state, state, path, reply)
	return reply, err
}

func (d *Delivery) PushCandidate(ctx context.Context, n int) error {
	if err := d.checkPull(ctx); err != nil {
		return err
	}
	key := fmt.Sprint(n)
	rounds, err := d.change(ctx, "candidate"+key, "publishing", key, nil)
	if err != nil {
		return err
	}
	a := rounds[key]
	if !a.ready() {
		return fmt.Errorf("missing tests or independent approvals")
	}
	if _, err = d.patch(ctx, a); err != nil {
		return err
	}
	if err = d.verifyIdentities(ctx, a); err != nil {
		return err
	}
	// Exact remote and ref. A direct child plus the lease gives a fast-forward
	// compare-and-swap even if another writer rewinds or deletes the branch.
	parent, err := gitText(ctx, testRepo(), "rev-parse", a.Commit+"^")
	if err != nil || strings.TrimSpace(parent) != d.head {
		return fmt.Errorf("wrong parent")
	}
	ref := "refs/heads/" + repairBranch
	_, err = gitText(ctx, testRepo(), "push", "--force-with-lease="+ref+":"+d.head, repairRemote, a.Commit+":"+ref)
	return err
}

// Each link must resolve to the right operation, seat, workflow and subject.
// Recompute trailers from the stored host record before an external write.
func (d *Delivery) attribution(ctx context.Context, launch, node, op, subject string) (identity.AgentIdentity, error) {
	var raw []byte
	var id identity.AgentIdentity
	var trailer string
	err := d.store.DB.QueryRowContext(ctx, `SELECT attribution,trailer FROM agent_sessions
 WHERE run_id=$1 AND launch=$2 AND node=$3 AND operation=$4 AND subject=$5`, d.run, launch, node, op, subject).Scan(&raw, &trailer)
	if err != nil {
		return id, fmt.Errorf("lookup %s attribution: %w", node, err)
	}
	if json.Unmarshal(raw, &id) != nil || id.Run != launch || trailer == "" || id.Trailer() != trailer {
		return id, fmt.Errorf("incomplete %s attribution", node)
	}
	return id, nil
}

func verifyTrailer(ctx context.Context, dir, commit string, builder identity.AgentIdentity) error {
	trailers, err := gitText(ctx, dir, "show", "-s", "--format=%(trailers:key=Generated-by)", commit)
	if err != nil || builder.Harness != "codex" || builder.Provider() != "openai" || builder.Trailer() == "" || !slices.Contains(strings.Split(trailers, "\n"), builder.Trailer()) {
		return fmt.Errorf("missing ACP builder trailer on candidate commit")
	}
	return nil
}

func (d *Delivery) verifyIdentities(ctx context.Context, a candidate) error {
	builder, err := d.attribution(ctx, a.AgentRun, "fix", "FixPatch", d.head)
	if err != nil {
		return err
	}
	if err = verifyTrailer(ctx, testRepo(), a.Commit, builder); err != nil {
		return err
	}
	claude, err := d.attribution(ctx, a.Votes["claude"].AgentRun, "claude", "ReviewPatch", a.Digest)
	if err != nil {
		return err
	}
	agy, err := d.attribution(ctx, a.Votes["agy"].AgentRun, "agy", "ReviewPatch", a.Digest)
	if err != nil {
		return err
	}
	if claude.Harness != "claude-code" || agy.Harness != "antigravity" || !identity.Independent(builder, claude, agy) {
		return fmt.Errorf("need independent builder and reviewer sessions and providers")
	}
	return nil
}
