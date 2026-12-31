package simhub

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A status of zero means the caller never received a response.
type Call struct {
	At        int64  `json:"at"`
	Method    string `json:"method"`
	Path      string `json:"path"`
	Status    int    `json:"status"`
	Committed bool   `json:"committed"`
	Fault     string `json:"fault,omitempty"`
	Held      bool   `json:"held,omitempty"`
}

// ServeHTTP exposes only the modeled GitHub endpoints. No network requests
// are made here. The caller decides where to send Drain's signed deliveries.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		http.Error(w, "invalid body", 400)
		return
	}
	h.mu.Lock()
	call, data := h.request(r.Method, r.URL.Path, body)
	h.mu.Unlock()
	switch call.Fault {
	case "timeout":
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
		panic(http.ErrAbortHandler)
	case "lost-ack":
		panic(http.ErrAbortHandler)
	case "rate-limit":
		w.Header().Set("Retry-After", "30")
		w.Header().Set("X-RateLimit-Remaining", "0")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(call.Status)
	_, _ = w.Write(data)
}

// Serialize the response while holding the same lock as the mutation. A
// webhook snapshot, an API read and a failed attempt each have a precise order.
func (h *Hub) request(method, path string, body []byte) (Call, []byte) {
	c := Call{At: h.now, Method: method, Path: path, Held: h.frozen != nil && method == "GET"}
	f := h.fault
	write := method == "PUT" || method == "POST" || method == "PATCH"
	match := f.Fault != "" && (f.Method == "" || f.Method == method) && (f.Path == "" || f.Path == path)
	if f.Fault == "lost-ack" && !write || f.Fault == "empty-association" && !(method == "GET" && strings.Contains(path, "/commits/") && strings.HasSuffix(path, "/pulls")) {
		match = false
	}
	if match {
		c.Fault = f.Fault
	}
	var result any
	switch c.Fault {
	case "503":
		c.Status, result = 503, object{"message": "Service unavailable"}
	case "rate-limit":
		c.Status, result = 403, object{"message": "API rate limit exceeded"}
	case "timeout":
	case "empty-association":
		c.Status, result = 200, []Pull{}
	default:
		c.Status, result = h.route(method, path, body)
		c.Committed = write && c.Status >= 200 && c.Status < 300
		if c.Fault == "lost-ack" {
			if c.Committed {
				c.Status = 0
			} else {
				c.Fault = ""
			}
		}
	}
	if c.Fault != "" {
		h.fault.Count--
		if h.fault.Count == 0 {
			h.fault = Step{}
		}
	}
	h.calls = append(h.calls, c)
	raw, _ := json.Marshal(result)
	return c, raw
}

func (h *Hub) route(method, path string, raw []byte) (int, any) {
	prefix := "/repos/" + h.repo.FullName + "/"
	missing := object{"message": "Not Found"}
	if !strings.HasPrefix(path, prefix) {
		return 404, missing
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	part := func(i int) string {
		if i >= len(parts) {
			return ""
		}
		return parts[i]
	}
	n, _ := strconv.Atoi(part(1))
	if method == "GET" {
		st := h.visible()
		p, ok := st.Pulls[n]
		switch {
		case len(parts) == 1 && part(0) == "pulls":
			return 200, listPulls(st, "")
		case len(parts) == 2 && part(0) == "pulls" && ok:
			return 200, p.wire()
		case len(parts) == 2 && part(0) == "issues" && st.Issues[n].Number > 0:
			return 200, st.Issues[n]
		case len(parts) == 3 && part(0) == "pulls" && part(2) == "reviews" && ok:
			return 200, append([]Review{}, st.Reviews[n]...)
		case len(parts) == 3 && part(0) == "commits" && part(2) == "pulls" && sha.MatchString(part(1)):
			return 200, listPulls(st, part(1))
		case len(parts) == 3 && part(0) == "actions" && part(1) == "jobs":
			id, _ := strconv.ParseInt(part(2), 10, 64)
			for _, j := range st.Jobs {
				if j.ID == id {
					return 200, j
				}
			}
		case (len(parts) == 4 || len(parts) == 6) && part(0) == "actions" && part(1) == "runs" && part(len(parts)-1) == "jobs":
			run, _ := strconv.ParseInt(part(2), 10, 64)
			attempt := 0
			if len(parts) == 6 {
				if part(3) != "attempts" {
					return 404, missing
				}
				attempt, _ = strconv.Atoi(part(4))
			} else {
				for _, j := range st.Jobs {
					if j.Run == run {
						attempt = max(attempt, j.Attempt)
					}
				}
			}
			jobs := []Job{}
			for _, j := range st.Jobs {
				if j.Run == run && j.Attempt == attempt {
					jobs = append(jobs, j)
				}
			}
			return 200, object{"total_count": len(jobs), "jobs": jobs}
		case len(parts) >= 4 && part(0) == "git" && part(1) == "ref" && part(2) == "heads":
			branch := strings.Join(parts[3:], "/")
			if head, ok := st.Branches[branch]; ok {
				return 200, gitRef(branch, head)
			}
		}
		return 404, missing
	}
	var b struct {
		SHA, Title, Event, State, Body string
		Commit                         string `json:"commit_id"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &b) != nil {
		return 400, object{"message": "Invalid JSON"}
	}
	s := Step{Number: n, SHA: b.SHA}
	status := 200
	switch {
	case method == "PUT" && len(parts) == 3 && part(0) == "pulls" && part(2) == "merge":
		p, ok := h.truth.Pulls[n]
		if !ok {
			return 404, missing
		}
		if b.SHA != "" && b.SHA != p.Head.SHA {
			return 409, object{"message": "Head changed"}
		}
		s.Op = "merge"
		s.SHA = p.Head.SHA
	case method == "PATCH" && len(parts) >= 4 && part(0) == "git" && part(1) == "refs" && part(2) == "heads":
		s.Op = "push"
		s.Branch = strings.Join(parts[3:], "/")
		for id, p := range h.truth.Pulls {
			if p.Head.Ref == s.Branch {
				s.Number = id
			}
		}
		if s.Number == 0 {
			return 404, missing
		}
	case method == "PATCH" && len(parts) == 2 && part(0) == "pulls":
		switch b.State {
		case "closed":
			s.Op = "close"
		case "open":
			s.Op = "reopen"
		default:
			return 422, object{"message": "Expected state open or closed"}
		}
	case method == "POST" && len(parts) == 3 && part(0) == "pulls" && part(2) == "reviews":
		status = 201
		s.Op = "review"
		s.Text = b.Body
		s.Actor = "fixture"
		s.SHA = b.Commit
		s.ID = 1
		for _, rs := range h.truth.Reviews {
			for _, r := range rs {
				s.ID = max(s.ID, r.ID+1)
			}
		}
		s.State = map[string]string{"APPROVE": "approved", "REQUEST_CHANGES": "changes_requested", "COMMENT": "commented"}[b.Event]
	case method == "POST" && len(parts) == 1 && part(0) == "issues":
		status = 201
		s.Op = "issue"
		s.Title = b.Title
		s.Number = 1
		for id := range h.truth.Pulls {
			s.Number = max(s.Number, id+1)
		}
		for id := range h.truth.Issues {
			s.Number = max(s.Number, id+1)
		}
	default:
		return 404, missing
	}
	if err := h.apply(s); err != nil {
		return 422, object{"message": err.Error()}
	}
	switch s.Op {
	case "merge":
		return status, object{"merged": true, "sha": s.SHA, "message": "Pull request merged"}
	case "push":
		return status, gitRef(s.Branch, s.SHA)
	case "review":
		rs := h.truth.Reviews[n]
		return status, rs[len(rs)-1]
	case "issue":
		return status, h.truth.Issues[s.Number]
	default:
		return status, h.truth.Pulls[n].wire()
	}
}
func gitRef(branch, head string) object {
	return object{"ref": "refs/heads/" + branch, "object": object{"type": "commit", "sha": head}}
}
func listPulls(st State, commit string) []Pull {
	out := []Pull{}
	for id, p := range st.Pulls {
		if commit == "" && p.State == "open" || commit != "" && slices.Contains(st.Commits[id], commit) {
			out = append(out, p.wire())
		}
	}
	slices.SortFunc(out, func(a, b Pull) int { return a.Number - b.Number })
	return out
}
