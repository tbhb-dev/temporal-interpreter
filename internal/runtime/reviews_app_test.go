package runtime

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
)

// Only the check endpoint is added here. SimHub still owns pull state,
// committed review IDs, lost replies and signed webhook snapshots.
func reviewAppClient(t *testing.T, h *simhub.Hub) *github.Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("/", h)
	var mu sync.Mutex
	var check github.CheckRun
	endpoint := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method != "GET" {
			if err := json.NewDecoder(r.Body).Decode(&check); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			check.ID = github.Ptr(int64(42))
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" {
			w.WriteHeader(http.StatusCreated)
		}
		json.NewEncoder(w).Encode(check)
	}
	mux.HandleFunc("POST /repos/org/repo/check-runs", endpoint)
	mux.HandleFunc("PATCH /repos/org/repo/check-runs/42", endpoint)
	mux.HandleFunc("GET /repos/org/repo/check-runs/42", endpoint)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	url := srv.URL + "/"
	gh, err := github.NewClient(github.WithHTTPClient(srv.Client()), github.WithURLs(&url, &url))
	if err != nil {
		t.Fatal(err)
	}
	return gh
}

func TestReviewsApp(t *testing.T) {
	git, commit := reviewRepo(t)
	base := commit("", "base")
	shared := commit(base, "shared")
	head := commit(shared, "topic")
	next := commit(head, "next")
	parallel := commit(base, "parallel")
	builder := identity.Start("codex-acp")
	builder.Open("builder", "", []identity.Option{{ID: "model", CurrentValue: "gpt-6"}})
	reviewer := identity.Start("claude-acp")
	reviewer.Open("reviewer", "", []identity.Option{{ID: "model", CurrentValue: "claude-one"}})
	for _, tc := range []struct {
		mode, want string
		reviews    int
	}{
		{"approve", "success", 1}, {"changes", "failure", 1}, {"same-agent", "failure", 0},
		{"head", "failure", 0}, {"absorbed", "failure", 0}, {"parallel", "failure", 0},
		{"late-head", "failure", 1}, {"lost", "success", 1}, {"dismiss", "failure", 1},
		{"missed", "failure", 1}, {"missed-frozen", "failure", 1}, {"duplicate", "failure", 2},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx := t.Context()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h, err := simhub.Run(simhub.Scenario{Repo: "org/repo", RepoID: 1, Installation: 2, Steps: []simhub.Step{
				{Op: "open", Number: 1, SHA: base}, {Op: "merge", Number: 1, SHA: base}, {Op: "open", Number: 2, SHA: head},
			}})
			must(err)
			h.Drain()
			gh := reviewAppClient(t, h)
			who := reviewer
			if tc.mode == "same-agent" {
				who = builder
			}
			body := "R8.1 · " + head + " · base " + base + "\n\n" + who.Trailer()
			current := func() bool {
				pr, _, err := gh.PullRequests.Get(ctx, "org", "repo", 2)
				must(err)
				tip, sha := pr.GetBase().GetSHA(), pr.GetHead().GetSHA()
				bases := strings.Fields(git("merge-base", "--all", tip, sha))
				return pr.GetState() == "open" && sha == head && tip == base && slices.Equal(bases, []string{base})
			}
			check, _, err := gh.Checks.CreateCheckRun(ctx, "org", "repo", github.CreateCheckRunOptions{Name: "conclusion", HeadSHA: head, Status: github.Ptr("in_progress")})
			must(err)
			push := simhub.Step{Op: "push", Number: 2, SHA: next}
			switch tc.mode {
			case "head":
				must(h.Apply(push))
			case "absorbed", "parallel":
				tip := shared
				if tc.mode == "parallel" {
					tip = parallel
				}
				must(h.Apply(simhub.Step{Op: "open", Number: 3, SHA: tip}))
				must(h.Apply(simhub.Step{Op: "merge", Number: 3, SHA: tip}))
			case "lost":
				must(h.Apply(simhub.Step{Op: "fault", Method: "POST", Fault: "lost-ack"}))
			}
			ids := map[int64]bool{} // once dismissed, a delayed submission cannot revive this ID
			if identity.Independent(builder, who) && current() {
				if tc.mode == "late-head" {
					must(h.Apply(push))
				}
				event := "APPROVE"
				if tc.mode == "changes" {
					event = "REQUEST_CHANGES"
				}
				review, _, err := gh.PullRequests.CreateReview(ctx, "org", "repo", 2, &github.PullRequestReviewRequest{CommitID: &head, Body: &body, Event: &event})
				if tc.mode == "lost" {
					if err == nil {
						t.Fatal("expected lost reply")
					}
				} else {
					must(err)
					if review.GetID() == 0 || review.GetBody() != body || review.GetCommitID() != head {
						t.Fatal(review)
					}
					ids[review.GetID()] = false
				}
			}
			if tc.mode == "duplicate" {
				must(h.Apply(simhub.Step{Op: "review", Number: 2, ID: 9, Actor: "fixture", SHA: head, Text: body, State: "approved"}))
			}
			consume := func(events []simhub.Delivery) {
				slices.Reverse(events)
				for _, d := range events {
					if d.Event != "pull_request_review" {
						continue
					}
					key := []byte("fixture")
					req, err := d.Request("http://fixture.invalid", key)
					must(err)
					payload, err := github.ValidatePayload(req, key)
					req.Body.Close()
					must(err)
					var e github.PullRequestReviewEvent
					must(json.Unmarshal(payload, &e))
					r := e.GetReview()
					if e.GetRepo().GetID() != 1 || e.GetInstallation().GetID() != 2 || e.GetPullRequest().GetNumber() != 2 || r.GetCommitID() != head || r.GetBody() != body || r.GetUser().GetLogin() != "fixture" {
						continue
					}
					ids[r.GetID()] = ids[r.GetID()] || e.GetAction() == "dismissed"
				}
			}
			reconcile := func() string {
				reviews, _, err := gh.PullRequests.ListReviews(ctx, "org", "repo", 2, nil)
				must(err)
				approved := false
				for _, r := range reviews {
					if r.GetCommitID() != head || r.GetUser().GetLogin() != "fixture" || r.GetBody() != body {
						continue
					}
					id := r.GetID()
					ids[id] = ids[id] || r.GetState() == "DISMISSED"
					approved = r.GetState() == "APPROVED" && !ids[id]
				}
				status := "failure"
				if current() && approved && len(ids) == 1 {
					status = "success"
				}
				_, _, err = gh.Checks.UpdateCheckRun(ctx, "org", "repo", check.GetID(), github.UpdateCheckRunOptions{Name: "conclusion", Status: github.Ptr("completed"), Conclusion: &status, CompletedAt: &github.Timestamp{Time: time.Now().UTC()}})
				must(err)
				got, _, err := gh.Checks.GetCheckRun(ctx, "org", "repo", check.GetID())
				must(err)
				if got.GetName() != "conclusion" || got.GetHeadSHA() != head || got.GetConclusion() != status {
					t.Fatal(got)
				}
				return status
			}
			if tc.mode == "dismiss" || strings.HasPrefix(tc.mode, "missed") {
				if reconcile() != "success" {
					t.Fatal("missing initial approval")
				}
				if tc.mode != "missed" {
					must(h.Apply(simhub.Step{Op: "hold"}))
				}
				must(h.Apply(simhub.Step{Op: "dismiss", Number: 2, ID: 1, Duplicate: tc.mode == "dismiss", Drop: strings.HasPrefix(tc.mode, "missed")}))
			}
			consume(h.Drain())
			if tc.mode == "lost" && len(ids) != 1 {
				t.Fatal("webhook did not recover receipt")
			}
			if tc.mode == "missed-frozen" {
				if reconcile() != "success" {
					t.Fatal("expected stale green before sync")
				}
				must(h.Apply(simhub.Step{Op: "sync"}))
			}
			got := reconcile()
			stored := h.Snapshot().Truth.Reviews[2]
			if got != tc.want || len(stored) != tc.reviews || len(ids) != tc.reviews {
				t.Fatal(got, stored, ids)
			}
			for _, r := range stored {
				if _, ok := ids[r.ID]; !ok {
					t.Fatal("missing ID", r.ID)
				}
			}
			t.Logf("reviews=%v conclusion=%s", ids, got)
		})
	}
}
