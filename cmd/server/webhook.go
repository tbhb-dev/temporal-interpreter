package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

// This listener has no API, static files or UI routes. GitHub posts to /.
func (s *server) webhook() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /{$}", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
		if err != nil {
			http.Error(w, "payload too large", 413)
			return
		}
		mac := hmac.New(sha256.New, s.secret)
		mac.Write(raw)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		if len(s.secret) == 0 || !hmac.Equal([]byte(expected), []byte(r.Header.Get("X-Hub-Signature-256"))) {
			http.Error(w, "invalid signature", 401)
			return
		}
		if r.Header.Get("X-GitHub-Event") != "issues" {
			s.acceptPull(w, r, raw)
			return
		}
		var event struct {
			Action     string
			Repository struct {
				FullName string `json:"full_name"`
			}
			Issue struct {
				ID     int64
				Number int
				Title  string
			}
		}
		if err = json.Unmarshal(raw, &event); err != nil {
			s.receipt(r, "invalid issue", "")
			http.Error(w, "bad event", 400)
			return
		}
		if event.Action != "opened" || event.Repository.FullName != "tbhb-dev/temporal-interpreter-test" || event.Issue.ID <= 0 {
			s.receipt(r, "filtered issue", "")
			w.WriteHeader(204)
			return
		}
		input := engine.Value{Tag: "Issue", Data: map[string]any{"number": event.Issue.Number, "repo": event.Repository.FullName, "title": event.Issue.Title}}
		id := fmt.Sprintf("github-issue-%d", event.Issue.ID)
		rev, err := s.save(r.Context(), s.example)
		if err == nil {
			err = s.start(r.Context(), id, rev, input, "fixture")
		}
		if err != nil {
			s.receipt(r, "start failed", "")
			http.Error(w, "could not start workflow", 503)
			return
		}
		s.receipt(r, "issue accepted", id)
		w.WriteHeader(202)
	})
	return mux
}
