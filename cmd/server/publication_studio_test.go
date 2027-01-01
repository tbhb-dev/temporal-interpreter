package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync/atomic"

	"github.com/tbhb-dev/simhub"
)

// One disposable run and one immutable intent. Keep the fixture table and
// simulator controls out of the normal worker and Studio server.
func inspectPublication(l *lab, h *simhub.Hub, p *reviewPublisher, id string) {
	t := l.t
	var intent string
	if err := l.DB.QueryRowContext(l.ctx, "SELECT intent FROM publication WHERE receipt=0").Scan(&intent); err != nil {
		t.Fatal(err)
	}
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
		err := l.DB.QueryRowContext(r.Context(), `SELECT json_build_object('intent',intent,'ids',evidence::text[],'checked',$2::boolean)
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
	out, err := exec.CommandContext(l.ctx, "node", "../../web/test/publication.cjs", srv.URL, id).CombinedOutput()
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
