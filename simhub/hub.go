// Package simhub models a repository, what API clients see, and the independent
// delivery of signed webhook snapshots. Only explicit steps advance time.
package simhub

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
)

type Scenario struct {
	Repo         string `json:"repo"`
	RepoID       int64  `json:"repo_id"`
	Installation int64  `json:"installation"`
	Steps        []Step `json:"steps"`
}

type Step struct {
	Op        string          `json:"op"`
	Number    int             `json:"number,omitempty"`
	SHA       string          `json:"sha,omitempty"`
	Branch    string          `json:"branch,omitempty"`
	Title     string          `json:"title,omitempty"`
	Text      string          `json:"text,omitempty"`
	Actor     string          `json:"actor,omitempty"`
	ID        int64           `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	State     string          `json:"state,omitempty"`
	Run       int64           `json:"run,omitempty"`
	Attempt   int             `json:"attempt,omitempty"`
	MS        int64           `json:"ms,omitempty"`
	Delay     int64           `json:"delay,omitempty"`
	Drop      bool            `json:"drop,omitempty"`
	Duplicate bool            `json:"duplicate,omitempty"`
	Delivery  string          `json:"delivery,omitempty"`
	Fault     string          `json:"fault,omitempty"`
	Path      string          `json:"path,omitempty"`
	Method    string          `json:"method,omitempty"`
	Count     int             `json:"count,omitempty"`
	Body      json.RawMessage `json:"body,omitempty"`
}

type Repo struct {
	ID       int64  `json:"id"`
	FullName string `json:"full_name"`
}
type Ref struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo Repo   `json:"repo"`
}
type Pull struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	State      string `json:"state"`
	Merged     bool   `json:"merged"`
	Head       Ref    `json:"head"`
	Base       Ref    `json:"base"`
	Generation int    `json:"generation,omitempty"`
}

// Generation is ground truth for test oracles. Real clients have to infer it.
func (p Pull) wire() Pull { p.Generation = 0; return p }

type Issue struct {
	ID     int64  `json:"id"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}
type Review struct {
	Body   string            `json:"body,omitempty"`
	ID     int64             `json:"id"`
	User   map[string]string `json:"user"`
	Commit string            `json:"commit_id"`
	State  string            `json:"state"`
}
type Job struct {
	ID         int64  `json:"id"`
	Run        int64  `json:"run_id"`
	Attempt    int    `json:"run_attempt"`
	Name       string `json:"name"`
	SHA        string `json:"head_sha"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}
type State struct {
	Pulls    map[int]Pull      `json:"pulls"`
	Issues   map[int]Issue     `json:"issues"`
	Reviews  map[int][]Review  `json:"reviews"`
	Jobs     []Job             `json:"jobs"`
	Branches map[string]string `json:"branches"`
	// Preserve prior associations for delayed jobs.
	Commits map[int][]string `json:"commits"`
}
type Delivery struct {
	ID    string          `json:"id"`
	Event string          `json:"event"`
	At    int64           `json:"at"`
	Body  json.RawMessage `json:"body"`
}

func (d Delivery) Request(url string, secret []byte) (*http.Request, error) {
	r, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(d.Body))
	if err != nil {
		return nil, err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(d.Body)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-GitHub-Delivery", d.ID)
	r.Header.Set("X-GitHub-Event", d.Event)
	r.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
	return r, nil
}

type Snapshot struct {
	Now       int64      `json:"now"`
	Truth     State      `json:"truth"`
	Visible   State      `json:"visible"`
	Held      bool       `json:"held"`
	Fault     string     `json:"fault,omitempty"`
	Calls     []Call     `json:"calls"`
	Pending   []Delivery `json:"pending"`
	Delivered []Delivery `json:"delivered"`
	Dropped   []Delivery `json:"dropped"`
}

type Hub struct {
	mu                          sync.Mutex
	repo                        Repo
	installation                int64
	now                         int64
	truth                       State
	frozen                      *State
	pending, delivered, dropped []Delivery
	seq, read                   int
	fault                       Step
	calls                       []Call
}

var repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
var sha = regexp.MustCompile(`^[a-f0-9]{40}$`)

func Run(sc Scenario) (*Hub, error) {
	if !repoName.MatchString(sc.Repo) || sc.RepoID <= 0 || sc.Installation <= 0 {
		return nil, fmt.Errorf("expected owner/repo, positive repo_id and installation")
	}
	h := &Hub{repo: Repo{sc.RepoID, sc.Repo}, installation: sc.Installation, truth: State{
		Pulls: map[int]Pull{}, Issues: map[int]Issue{}, Reviews: map[int][]Review{}, Jobs: []Job{}, Branches: map[string]string{"main": strings.Repeat("0", 40)}, Commits: map[int][]string{},
	}}
	for i, s := range sc.Steps {
		if err := h.Apply(s); err != nil {
			return nil, fmt.Errorf("step %d (%s): %w", i+1, s.Op, err)
		}
	}
	return h, nil
}

// Only internal JSON data with bounded integer fields goes through clone.
func clone[T any](v T) T {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var result T
	if err = json.Unmarshal(b, &result); err != nil {
		panic(err)
	}
	return result
}
func (h *Hub) visible() State {
	if h.frozen != nil {
		return *h.frozen
	}
	return h.truth
}
func (h *Hub) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return clone(Snapshot{h.now, h.truth, h.visible(), h.frozen != nil, h.fault.Fault, h.calls, h.pending, h.delivered, h.dropped})
}

// Drain returns newly due deliveries once. Snapshot retains the entire trace.
func (h *Hub) Drain() []Delivery {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := clone(h.delivered[h.read:])
	h.read = len(h.delivered)
	return out
}
func (h *Hub) Apply(s Step) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.apply(s)
}

func (h *Hub) apply(s Step) error {
	if s.Delay < 0 || s.MS < 0 || s.MS > 1e12 || s.Delay > 1e12 || s.Drop && (s.Duplicate || s.Delay > 0) {
		return fmt.Errorf("invalid timing or conflicting delivery options")
	}
	if s.MS != 0 && s.Op != "advance" {
		return fmt.Errorf("ms requires advance")
	}
	switch s.Op {
	case "advance", "hold", "sync", "fault", "request":
		if s.Delay != 0 || s.Drop || s.Duplicate {
			return fmt.Errorf("delivery options require an event")
		}
		switch s.Op {
		case "advance":
			h.now += s.MS
			for len(h.pending) > 0 && h.pending[0].At <= h.now {
				h.delivered = append(h.delivered, h.pending[0])
				h.pending = h.pending[1:]
			}
		case "hold":
			if h.frozen != nil {
				return fmt.Errorf("reads already held")
			}
			snapshot := clone(h.truth)
			h.frozen = &snapshot
		case "sync":
			h.frozen = nil
		case "request":
			if s.Method == "" {
				s.Method = "GET"
			}
			if !strings.HasPrefix(s.Path, "/repos/") {
				return fmt.Errorf("expected /repos/ path")
			}
			h.request(s.Method, s.Path, s.Body)
		case "fault":
			if !slices.Contains([]string{"503", "rate-limit", "timeout", "lost-ack", "empty-association"}, s.Fault) {
				return fmt.Errorf("unknown fault %q", s.Fault)
			}
			if h.fault.Fault != "" {
				return fmt.Errorf("fault already armed")
			}
			if s.Count < 0 {
				return fmt.Errorf("invalid count")
			}
			if s.Count == 0 {
				s.Count = 1
			}
			h.fault = s
		}
		return nil
	case "replay":
		for _, ds := range [][]Delivery{h.delivered, h.dropped, h.pending} {
			for _, d := range ds {
				if d.ID == s.Delivery {
					h.queue(d, s)
					return nil
				}
			}
		}
		return fmt.Errorf("unknown delivery %q", s.Delivery)
	}
	event, payload, err := h.change(s)
	if err != nil {
		return err
	}
	payload["repository"] = h.repo
	payload["installation"] = map[string]int64{"id": h.installation}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	h.seq++
	h.queue(Delivery{ID: fmt.Sprintf("d-%04d", h.seq), Event: event, Body: body}, s)
	return nil
}

func (h *Hub) queue(d Delivery, s Step) {
	d.At = h.now + s.Delay
	if s.Drop {
		h.dropped = append(h.dropped, d)
		return
	}
	if s.Delay == 0 {
		h.delivered = append(h.delivered, d)
		if s.Duplicate {
			h.delivered = append(h.delivered, d)
		}
		return
	}
	// Stable order at equal timestamps, including redeliveries.
	i := len(h.pending)
	for i > 0 && h.pending[i-1].At > d.At {
		i--
	}
	h.pending = slices.Insert(h.pending, i, d)
	if s.Duplicate {
		h.pending = slices.Insert(h.pending, i, d)
	}
}
