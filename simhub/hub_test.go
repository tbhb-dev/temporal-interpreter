package simhub_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	sim "github.com/tbhb-dev/simhub"
)

var a, b = strings.Repeat("a", 40), strings.Repeat("b", 40)

func fixture(t *testing.T) *sim.Hub {
	t.Helper()
	h, err := sim.Run(sim.Scenario{Repo: "org/repo", RepoID: 1, Installation: 2, Steps: []sim.Step{{Op: "open", Number: 7, Branch: "feat/x", SHA: a}}})
	if err != nil {
		t.Fatal(err)
	}
	return h
}
func apply(t *testing.T, h *sim.Hub, steps ...sim.Step) {
	t.Helper()
	for _, s := range steps {
		if err := h.Apply(s); err != nil {
			t.Fatal(s, err)
		}
	}
}
func TestIndependentViews(t *testing.T) {
	h := fixture(t)
	apply(t, h, sim.Step{Op: "hold"}, sim.Step{Op: "job", Number: 7, ID: 4, Name: "build", State: "success", Delay: 80}, sim.Step{Op: "push", Number: 7, SHA: b, Drop: true}, sim.Step{Op: "review", Number: 7, Actor: "ann", State: "approved", ID: 42, Duplicate: true})
	ds := h.Drain()
	if len(ds) != 3 || ds[1].ID != ds[2].ID || len(h.Drain()) != 0 {
		t.Fatal(ds)
	}
	view := h.Snapshot()
	if view.Truth.Pulls[7].Head.SHA != b || view.Visible.Pulls[7].Head.SHA != a || len(view.Pending) != 1 || len(view.Dropped) != 1 {
		t.Fatal(view)
	}
	delete(view.Truth.Pulls, 7)
	apply(t, h, sim.Step{Op: "advance", MS: 79}, sim.Step{Op: "sync"})
	if len(h.Drain()) != 0 || h.Snapshot().Visible.Pulls[7].Head.SHA != b {
		t.Fatal("snapshot or timing")
	}
	apply(t, h, sim.Step{Op: "advance", MS: 1}, sim.Step{Op: "replay", Delivery: view.Dropped[0].ID})
	ds = h.Drain()
	if len(ds) != 2 || !strings.Contains(string(ds[0].Body), a) || ds[1].ID != view.Dropped[0].ID {
		t.Fatal(ds)
	}
	r, err := ds[0].Request("http://localhost/", []byte("fixture"))
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("fixture"))
	io.Copy(mac, r.Body)
	if r.Header.Get("X-Hub-Signature-256") != fmt.Sprintf("sha256=%x", mac.Sum(nil)) || r.Header.Get("X-GitHub-Event") != "workflow_job" {
		t.Fatal("signature")
	}
	apply(t, h, sim.Step{Op: "dismiss", Number: 7, ID: 42}, sim.Step{Op: "push", Number: 7, SHA: a})
	st := h.Snapshot().Truth
	if st.Reviews[7][0].State != "DISMISSED" || st.Pulls[7].Generation != 3 {
		t.Fatal(st)
	}
}
func TestFaults(t *testing.T) {
	h := fixture(t)
	srv := httptest.NewServer(h)
	defer srv.Close()
	path := "/repos/org/repo/"
	get := func(p string, status int) string {
		r, err := srv.Client().Get(srv.URL + path + p)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		if r.StatusCode != status {
			t.Fatal(r.Status)
		}
		if status == 403 && r.Header.Get("Retry-After") != "30" {
			t.Fatal("retry header")
		}
		raw, _ := io.ReadAll(r.Body)
		return string(raw)
	}
	apply(t, h, sim.Step{Op: "fault", Path: path + "pulls/7", Count: 2, Fault: "rate-limit"})
	get("pulls", 200)
	get("pulls/7", 403)
	get("pulls/7", 403)
	get("pulls/7", 200)
	apply(t, h, sim.Step{Op: "fault", Fault: "empty-association"})
	if get("commits/"+a+"/pulls", 200) != "[]" || !strings.Contains(get("commits/"+a+"/pulls", 200), a) {
		t.Fatal("association")
	}
	apply(t, h, sim.Step{Op: "fault", Fault: "lost-ack"})
	makeWrite := func(method, p, sha string) *http.Request {
		r, _ := http.NewRequest(method, srv.URL+path+p, strings.NewReader(fmt.Sprintf(`{"sha":%q}`, sha)))
		return r
	}
	_, err := srv.Client().Do(makeWrite("PATCH", "git/refs/heads/feat/x", b))
	if err == nil {
		t.Fatal("expected dropped connection")
	}
	calls := h.Snapshot().Calls
	if !calls[len(calls)-1].Committed || !strings.Contains(get("git/ref/heads/feat/x", 200), b) {
		t.Fatal(calls)
	}
	for _, v := range []struct {
		head string
		code int
	}{{a, 409}, {b, 200}, {b, 422}} {
		res, err := srv.Client().Do(makeWrite("PUT", "pulls/7/merge", v.head))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != v.code {
			t.Fatal(res.Status)
		}
	}
}
func TestRerunsAndDeliveryOrder(t *testing.T) {
	h := fixture(t)
	h.Drain()
	for i, state := range []string{"failure", "success"} {
		apply(t, h, sim.Step{Op: "job", Name: "CI", Number: 7, ID: int64(i + 1), Run: 11, Attempt: i + 1, State: state, Delay: 10})
	}
	apply(t, h, sim.Step{Op: "advance", MS: 10})
	d := h.Drain()
	if len(d) != 2 || d[0].ID != "d-0002" || d[1].ID != "d-0003" {
		t.Fatal(d)
	}
	for path, want := range map[string]string{"jobs": "success", "attempts/1/jobs": "failure"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/repos/org/repo/actions/runs/11/"+path, nil))
		var result struct{ Jobs []sim.Job }
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || len(result.Jobs) != 1 || result.Jobs[0].Conclusion != want {
			t.Fatal(result, err)
		}
	}
}
func TestDeterministicShrink(t *testing.T) {
	found := 0
	for seed := range uint64(1000) {
		sc := sim.Generate(seed, 14)
		if _, err := sim.Run(sc); err != nil {
			t.Fatal(seed, err)
		}
		if !reflect.DeepEqual(sc, sim.Generate(seed, 14)) {
			t.Fatal("seed drift")
		}
		if found > 0 || sim.StaleGreen(sc) == nil {
			continue
		}
		found++
		small, err := sim.Shrink(sc, func(s sim.Scenario) bool { return sim.StaleGreen(s) != nil })
		if err != nil || len(small.Steps) >= len(sc.Steps) || sim.StaleGreen(small) == nil {
			t.Fatal(small, err)
		}
		for i := range small.Steps {
			sub := small
			sub.Steps = append(append([]sim.Step{}, small.Steps[:i]...), small.Steps[i+1:]...)
			if _, err := sim.Run(sub); err == nil && sim.StaleGreen(sub) != nil {
				t.Fatal("not minimal")
			}
		}
	}
	if found == 0 {
		t.Fatal("no counterexample")
	}
}
func TestConcurrentMerge(t *testing.T) {
	h := fixture(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); _ = h.Apply(sim.Step{Op: "merge", Number: 7, SHA: a}); h.Snapshot() }()
	}
	wg.Wait()
	if len(h.Drain()) != 2 || !h.Snapshot().Truth.Pulls[7].Merged {
		t.Fatal("expected one merge")
	}
}

func TestReviewBody(t *testing.T) {
	h := fixture(t)
	for _, method := range []string{"POST", "GET"} {
		res := httptest.NewRecorder()
		h.ServeHTTP(res, httptest.NewRequest(method, "/repos/org/repo/pulls/7/reviews", strings.NewReader(`{"event":"APPROVE","body":"request 8"}`)))
		if res.Code/100 != 2 || !strings.Contains(res.Body.String(), `"body":"request 8"`) {
			t.Fatalf("%s: %d %s", method, res.Code, res.Body)
		}
	}
}
