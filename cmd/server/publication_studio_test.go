package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"

	"github.com/google/go-github/v88/github"
	"github.com/tbhb-dev/simhub"
)

func TestStudioOperators(t *testing.T) {
	if os.Getenv("STUDIO_PUBLICATION") != "1" {
		t.Skip("requires Studio and Chrome")
	}
	l := newLab(t)
	h, err := simhub.Run(simhub.Scenario{Repo: "demo/orbit", RepoID: 1, Installation: 2, Steps: []simhub.Step{
		{Op: "open", Number: 7, SHA: campaignHead}, {Op: "hold"}, {Op: "fault", Method: "POST", Fault: "lost-ack"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	h.Drain()
	srv := httptest.NewServer(h)
	defer srv.Close()
	p := &reviewPublisher{db: l.DB, url: srv.URL + fixturePull + "/reviews", reserve: true, retainIDs: true}
	run := startPublisher(l, p, true)()
	l.finish(run, "unresolved")
	if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
		t.Fatal(err)
	}
	inspectPublication(l, h, p, run.GetID(), true)
	snap := h.Snapshot()
	if len(snap.Truth.Reviews[7]) != 1 || snap.Truth.Reviews[7][0].State != "DISMISSED" {
		t.Fatal(snap.Truth.Reviews)
	}
}

// Release two older listing responses only after the dismissal and delayed
// submission have both been recorded. No approval state comes from the UI.
func dismissDuringLookup(l *lab, h *simhub.Hub, p *reviewPublisher, intent string) {
	t := l.t
	if err := h.Apply(simhub.Step{Op: "dismiss", Number: 7, ID: 1}); err != nil {
		t.Fatal(err)
	}
	events := h.Drain()
	if len(events) != 2 {
		t.Fatal(len(events))
	}
	for i := 1; i >= 0; i-- {
		secret := []byte("fixture")
		req, err := events[i].Request("http://fixture.invalid", secret)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := github.ValidatePayload(req, secret)
		req.Body.Close()
		var e github.PullRequestReviewEvent
		if err != nil || json.Unmarshal(raw, &e) != nil {
			t.Fatal("bad delivery", err)
		}
		r := e.GetReview()
		if e.GetRepo().GetID() != 1 || e.GetInstallation().GetID() != 2 || e.GetPullRequest().GetNumber() != 7 || r.GetCommitID() != campaignHead || r.GetBody() != intent || r.GetID() != 1 || r.GetUser().GetLogin() != "fixture" {
			t.Fatal(e)
		}
		if i == 1 && e.GetAction() == "dismissed" {
			l.exec("INSERT INTO dismissed VALUES($1)", r.GetID())
		} else if i == 0 && e.GetAction() == "submitted" {
			if _, err := p.mergeReceipts(l.ctx, intent, []int64{r.GetID()}); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Fatal(e)
		}
	}
}

// One disposable run and one immutable intent. Keep the fixture table and
// simulator controls out of the normal worker and Studio server.
func inspectPublication(l *lab, h *simhub.Hub, p *reviewPublisher, id string, competing bool) {
	t := l.t
	var intent string
	if err := l.DB.QueryRowContext(l.ctx, "SELECT intent FROM publication WHERE receipt=0").Scan(&intent); err != nil {
		t.Fatal(err)
	}
	l.exec("CREATE TABLE dismissed(review bigint PRIMARY KEY)")
	captured := make(chan struct{}, 2)
	release := make(chan struct{})
	var checked atomic.Bool
	path := "/api/runs/" + id
	handler := l.api()
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, httptest.NewRequestWithContext(r.Context(), "GET", "http://127.0.0.1:8090"+r.URL.Path, nil))
	})
	mux := http.NewServeMux()
	mux.Handle("GET /api/runs", api)
	mux.Handle("GET /api/revisions", api)
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, r)
		var run map[string]json.RawMessage
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &run) != nil {
			http.Error(w, "run unavailable", 500)
			return
		}
		var evidence json.RawMessage
		err := l.DB.QueryRowContext(r.Context(), `SELECT json_build_object('intent',intent,'ids',evidence::text[],'checked',$2::boolean,
 'dismissed',EXISTS(SELECT FROM dismissed WHERE review=ANY(evidence)))
 FROM publication WHERE intent=$1`, intent, checked.Load()).Scan(&evidence)
		if err != nil {
			fail(w, err)
			return
		}
		run["publication"] = evidence
		send(w, run)
	})
	mux.HandleFunc("POST "+path+"/reconcile", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Intent string `json:"intent"`
		}
		if read(w, r, &in) != nil || in.Intent != intent {
			http.Error(w, "stale publication", 409)
			return
		}
		// A lookup can append evidence. It has no dispatch or retry branch.
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", fixturePull+"/reviews", nil))
		var reviews []simhub.Review
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reviews) != nil {
			http.Error(w, "listing unavailable", 502)
			return
		}
		var ids []int64
		for _, v := range reviews {
			if v.ID > 0 && v.Commit == campaignHead && v.User["login"] == "fixture" && v.Body == intent {
				ids = append(ids, v.ID)
			}
		}
		if competing && len(reviews) == 1 && reviews[0].State == "APPROVED" {
			captured <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if len(ids) > 0 {
			if _, err := p.mergeReceipts(r.Context(), intent, ids); err != nil {
				fail(w, err)
				return
			}
		}
		checked.Store(true)
		send(w, true)
	})
	mux.HandleFunc("POST /sync", func(w http.ResponseWriter, r *http.Request) {
		if err := h.Apply(simhub.Step{Op: "sync"}); err != nil {
			fail(w, err)
			return
		}
		send(w, true)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	before := len(h.Snapshot().Calls)
	mode := "single"
	if competing {
		mode = "competing"
	}
	cmd := exec.CommandContext(l.ctx, "node", "../../web/test/publication.cjs", srv.URL, id, mode)
	var out []byte
	var err error
	done := make(chan struct{})
	go func() { defer close(done); out, err = cmd.CombinedOutput() }()
	if competing {
		func() {
			defer close(release)
			for range 2 {
				select {
				case <-captured:
				case <-done:
					t.Fatalf("missing concurrent lookup: %v %s", err, out)
				}
			}
			dismissDuringLookup(l, h, p, intent)
		}()
	}
	<-done
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	calls := h.Snapshot().Calls[before:]
	if len(calls) != 3 {
		t.Fatal(calls)
	}
	for _, c := range calls {
		if c.Method != "GET" {
			t.Fatal(c)
		}
	}
	t.Logf("Studio %s", out)
}
