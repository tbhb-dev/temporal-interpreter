package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

// One fixture repo, one pinned run and two mandatory jobs. The host owns
// the policy. No graph-provided checks or permissions enter this predicate.
func publicationEvidence(ctx context.Context, gh *github.Client, sha string) (string, error) {
	ref, _, err := gh.Git.GetRef(ctx, "org", "repo", "heads/topic")
	if err != nil {
		return "", err
	}
	if ref.GetRef() != "refs/heads/topic" || ref.GetObject().GetSHA() != sha {
		return "unconfirmed", nil
	}
	run, _, err := gh.Actions.GetWorkflowRunByID(ctx, "org", "repo", 81)
	if err != nil {
		return "", err
	}
	if run.GetID() != 81 || run.GetWorkflowID() != 17 || run.GetHeadSHA() != sha || run.GetRunAttempt() < 1 || run.GetStatus() != "completed" || run.GetConclusion() != "success" {
		return "run", nil
	}
	jobs, _, err := gh.Actions.ListWorkflowJobs(ctx, "org", "repo", 81, nil)
	if err != nil {
		return "", err
	}
	need := map[string]bool{"lint": true, "test": true}
	if jobs.GetTotalCount() != len(jobs.Jobs) {
		return "jobs", nil
	}
	for _, job := range jobs.Jobs {
		if job.GetRunID() != run.GetID() || job.GetRunAttempt() != int64(run.GetRunAttempt()) || job.GetHeadSHA() != sha {
			return "identity", nil
		}
		if pending, required := need[job.GetName()]; required {
			if !pending || job.GetStatus() != "completed" || job.GetConclusion() != "success" {
				return "jobs", nil
			}
			need[job.GetName()] = false
		}
	}
	for _, pending := range need {
		if pending {
			return "jobs", nil
		}
	}
	pr, _, err := gh.PullRequests.Get(ctx, "org", "repo", 7)
	if err != nil {
		return "", err
	}
	if pr.GetState() != "open" || pr.GetHead().GetRef() != "topic" || pr.GetHead().GetSHA() != sha {
		return "pull", nil
	}
	return "observed-green", nil
}

func TestPublicationEvidence(t *testing.T) {
	old, candidate, other := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	for _, test := range []struct{ mode, want string }{
		{"control", "observed-green"}, {"held", "unconfirmed"}, {"competing", "unconfirmed"},
		{"wrong-workflow", "run"}, {"old-run", "run"}, {"running", "run"}, {"rerun", "identity"},
		{"missing", "jobs"}, {"duplicate", "jobs"}, {"skipped", "jobs"}, {"failed", "jobs"}, {"old-job", "identity"},
		{"closed", "pull"}, {"held-competitor", "observed-green"}, {"held-rerun", "observed-green"},
	} {
		t.Run(test.mode, func(t *testing.T) {
			mode := test.mode
			ctx := t.Context()
			h, err := simhub.Run(simhub.Scenario{Repo: "org/repo", RepoID: 1, Installation: 1, Steps: []simhub.Step{{Op: "open", Number: 7, Branch: "topic", SHA: old}}})
			if err != nil {
				t.Fatal(err)
			}
			apply := func(step simhub.Step) {
				t.Helper()
				if err := h.Apply(step); err != nil {
					t.Fatal(err)
				}
			}
			// simhub exposes jobs. Supply an independent run summary to permit
			// skew between the two endpoints, even with a green summary.
			summary := map[string]any{"id": 81, "workflow_id": 17, "head_sha": candidate, "run_attempt": 1, "status": "completed", "conclusion": "success"}
			switch mode {
			case "wrong-workflow":
				summary["workflow_id"] = 18
			case "old-run":
				summary["head_sha"] = old
			case "running":
				summary["status"] = "in_progress"
			}
			mux := http.NewServeMux()
			mux.HandleFunc("GET /repos/org/repo/actions/runs/81", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(summary); err != nil {
					t.Error(err)
				}
			})
			mux.Handle("/", h)
			srv := httptest.NewServer(mux)
			defer srv.Close()
			base := srv.URL + "/"
			gh, err := github.NewClient(github.WithHTTPClient(srv.Client()), github.WithURLs(&base, &base))
			if err != nil {
				t.Fatal(err)
			}
			apply(simhub.Step{Op: "hold"})
			apply(simhub.Step{Op: "fault", Method: "PATCH", Fault: "lost-ack"})
			if _, _, err = gh.Git.UpdateRef(ctx, "org", "repo", "heads/topic", github.UpdateRef{SHA: candidate}); err == nil {
				t.Fatal("expected lost acknowledgment")
			}
			check := func(want string) {
				t.Helper()
				got, err := publicationEvidence(ctx, gh, candidate)
				if err != nil || got != want {
					t.Fatalf("got %q %v want %q", got, err, want)
				}
			}
			check("unconfirmed")
			job := func(id int64, attempt int, name, state, sha string) {
				apply(simhub.Step{Op: "job", Number: 7, Run: 81, ID: id, Attempt: attempt, Name: name, State: state, SHA: sha})
			}
			job(1, 1, "lint", "success", candidate)
			switch mode {
			case "missing":
			case "skipped":
				job(2, 1, "test", "skipped", candidate)
			case "failed":
				job(2, 1, "test", "failure", candidate)
			case "old-job":
				job(2, 1, "test", "success", old)
			default:
				job(2, 1, "test", "success", candidate)
			}
			if mode == "duplicate" {
				job(3, 1, "test", "success", candidate)
			}
			if mode != "held" {
				apply(simhub.Step{Op: "sync"})
			}
			if strings.HasPrefix(mode, "held-") {
				apply(simhub.Step{Op: "hold"})
			}
			switch mode {
			case "competing", "held-competitor":
				apply(simhub.Step{Op: "push", Number: 7, SHA: other})
			case "rerun", "held-rerun":
				job(4, 2, "test", "failure", candidate)
			case "closed":
				apply(simhub.Step{Op: "close", Number: 7})
			}
			check(test.want)
			if mode == "held-competitor" || mode == "held-rerun" {
				apply(simhub.Step{Op: "sync"})
				if mode == "held-rerun" {
					check("identity")
				} else {
					check("unconfirmed")
				}
			}
			writes := 0
			for _, call := range h.Snapshot().Calls {
				if call.Method != "GET" {
					writes++
					if call.Method != "PATCH" || !call.Committed || call.Fault != "lost-ack" {
						t.Fatal(call)
					}
				}
			}
			if writes != 1 {
				t.Fatal(writes)
			}
			t.Logf("evidence=%s writes=%d", test.want, writes)
		})
	}
}

// Dry run only. A graph can decline to request a merge or omit its own
// check entirely. The host evaluates the actual caller against its own set.
func TestMergeAuthority(t *testing.T) {
	parse := func(name, source string) *cedar.PolicySet {
		t.Helper()
		ps, err := cedar.NewPolicySetFromBytes(name, []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		return ps
	}
	host := parse("host", `permit(principal == Actor::"operator", action == Action::"merge", resource == Pull::"org/repo/7");`)
	allows := func(ps *cedar.PolicySet, actor string) bool {
		t.Helper()
		d, diag := ps.IsAuthorized(cedar.EntityMap{}, cedar.Request{
			Principal: cedar.NewEntityUID("Actor", cedar.String(actor)),
			Action:    cedar.NewEntityUID("Action", "merge"),
			Resource:  cedar.NewEntityUID("Pull", "org/repo/7"),
		})
		if len(diag.Errors) != 0 {
			t.Fatal(diag.Errors)
		}
		return d == cedar.Allow
	}
	for _, edit := range []struct {
		name, code string
		request    bool
	}{
		{"deny", "forbid(principal, action, resource);", false},
		{"self-grant", "permit(principal, action, resource);", true},
		{"deleted", "", true},
	} {
		t.Run(edit.name, func(t *testing.T) {
			requested := edit.code == "" || allows(parse("graph", edit.code), "workflow")
			if requested != edit.request {
				t.Fatal("unexpected graph result")
			}
			if requested && allows(host, "workflow") {
				t.Fatal("graph acquired authority")
			}
			if !allows(host, "operator") {
				t.Fatal("positive control denied")
			}
		})
	}
}
