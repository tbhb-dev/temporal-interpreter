package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tbhb-dev/simhub"
)

const fixturePull = "/repos/demo/orbit/pulls/7"

func forgeRead(t *testing.T, h *simhub.Hub, path string, dst any) {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/repos/demo/orbit/"+path, nil))
	if w.Code != 200 {
		t.Fatalf("GET %s: %d", path, w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
		t.Fatal(err)
	}
}

func mergeFixture(h *simhub.Hub, head string) int {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("PUT", fixturePull+"/merge", strings.NewReader(fmt.Sprintf(`{"sha":%q}`, head))))
	return w.Code
}

// The consumer can read and merge but never invokes the publisher to
// resolve a missing approval. A dismissed review must not trigger a POST.
func TestApprovalConsumer(t *testing.T) {
	for _, tc := range []struct {
		name             string
		before, after    []string
		strict           bool
		active           int
		history          string
		status, atCommit int
	}{
		{"one", nil, nil, false, 1, "posted", 200, 1},
		{"two", []string{"copy"}, nil, false, 2, "conflict", 0, 2},
		{"dismiss-first", []string{"copy", "observe", "dismiss1"}, nil, false, 1, "conflict", 200, 1},
		{"dismiss-second", []string{"copy", "observe", "dismiss2"}, nil, false, 1, "conflict", 200, 1},
		{"historical-veto", []string{"copy", "observe", "dismiss2"}, nil, true, 1, "conflict", 0, 1},
		{"dismiss-both", []string{"copy", "observe", "dismiss2", "dismiss1"}, nil, false, 0, "conflict", 0, 0},
		{"audit-dismissed", []string{"copy", "dismiss2"}, nil, true, 1, "conflict", 0, 1},
		{"missed-copy", []string{"copy", "dismiss2"}, nil, true, 1, "posted", 200, 1},
		{"dismiss-only", []string{"dismiss1"}, nil, false, 0, "posted", 0, 0},
		{"hidden-dismissal", []string{"hold", "dismiss1"}, nil, true, 1, "posted", 200, 0},
		{"late-dismissal", nil, []string{"dismiss1"}, true, 1, "posted", 200, 0},
		{"late-copy", nil, []string{"copy"}, true, 1, "posted", 200, 2},
		{"late-push", nil, []string{"push"}, true, 1, "posted", 409, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newLab(t)
			h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{{Op: "open", Number: 7, SHA: campaignHead}}})
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)
			pub := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
			start := startPublisher(l, pub, true)
			l.finish(start(), "posted")
			var key string
			if err := l.DB.QueryRowContext(l.ctx, "SELECT intent FROM publication").Scan(&key); err != nil {
				t.Fatal(err)
			}
			observe := func() (int, string) {
				var reviews []simhub.Review
				forgeRead(t, h, "pulls/7/reviews", &reviews)
				ids := []int64{}
				active := 0
				for _, r := range reviews {
					if r.User["login"] != "fixture" || r.Body != key || r.Commit != campaignHead {
						continue
					}
					if r.State == "APPROVED" {
						active++
					}
					if r.State == "APPROVED" || (tc.name == "audit-dismissed" && r.State == "DISMISSED") {
						ids = append(ids, r.ID)
					}
				}
				result, err := pub.mergeReceipts(l.ctx, key, ids)
				if err != nil {
					t.Fatal(err)
				}
				return active, result.Value.Data["phase"].(string)
			}
			apply := func(events []string) {
				for _, event := range events {
					step := simhub.Step{Op: event, Number: 7}
					switch event {
					case "observe":
						observe()
						continue
					case "copy":
						step = simhub.Step{Op: "review", Number: 7, ID: 2, Actor: "fixture", Text: key, State: "approved"}
					case "dismiss1", "dismiss2":
						step.Op = "dismiss"
						step.ID = int64(event[len(event)-1] - '0')
					case "push":
						step.SHA = strings.Repeat("b", 40)
					}
					if err := h.Apply(step); err != nil {
						t.Fatal(err)
					}
				}
			}
			apply(tc.before)
			active, history := observe()
			allowed := active == 1 && (!tc.strict || history == "posted")
			apply(tc.after)
			// Truth is used only to grade the decision. No more changes until PUT.
			truth := h.Snapshot().Truth
			current := 0
			for _, r := range truth.Reviews[7] {
				if r.State == "APPROVED" && r.Commit == truth.Pulls[7].Head.SHA && r.Body == key {
					current++
				}
			}
			status := 0
			if allowed {
				status = mergeFixture(h, campaignHead)
			}
			snap := h.Snapshot()
			if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
				t.Fatal(err)
			}
			final, record := observe()
			t.Logf("read=%d history=%s at-write=%d PUT=%d merged=%t final-on-A=%d/%s", active, history, current, status, snap.Truth.Pulls[7].Merged, final, record)
			if active != tc.active || history != tc.history || status != tc.status || current != tc.atCommit || snap.Truth.Pulls[7].Merged != (status == 200) {
				t.Fatal("unexpected decision")
			}
			if (record == "conflict") != (len(truth.Reviews[7]) == 2 && tc.name != "missed-copy") {
				t.Fatal("lost duplicate")
			}
			posts := 0
			for _, c := range h.Snapshot().Calls {
				if c.Method == "POST" {
					posts++
				}
			}
			if posts != 1 {
				t.Fatal("consumer republished", posts)
			}
		})
	}
}
