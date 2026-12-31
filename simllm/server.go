// Package simllm serves scripted model responses to unmodified agent harnesses.
// It never calls upstream providers or stores prompts, tokens or request headers.
package simllm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Tool struct {
	Namespace string         `json:"namespace,omitempty"`
	ID        string         `json:"id,omitempty"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input"`
}
type Reply struct {
	Text       string   `json:"text,omitempty"`
	Chunks     []string `json:"chunks,omitempty"`
	Tool       *Tool    `json:"tool,omitempty"`
	Status     int      `json:"status,omitempty"`
	RetryAfter int      `json:"retry_after,omitempty"`
	DelayMS    int      `json:"delay_ms,omitempty"`
	Fault      string   `json:"fault,omitempty"`
	Stop       string   `json:"stop,omitempty"`
}
type Rule struct {
	API        string  `json:"api,omitempty"`
	Model      string  `json:"model,omitempty"`
	Contains   string  `json:"contains,omitempty"`
	ToolResult bool    `json:"tool_result,omitempty"`
	Replies    []Reply `json:"replies"`
	RepeatLast bool    `json:"repeat_last,omitempty"`
}
type Call struct {
	ID         int    `json:"id"`
	API        string `json:"api"`
	Model      string `json:"model"`
	Stream     bool   `json:"stream"`
	ToolResult bool   `json:"tool_result"`
	Rule       int    `json:"rule"`
	Status     int    `json:"status"`
	Fault      string `json:"fault,omitempty"`
}
type Server struct {
	mu    sync.Mutex
	rules []Rule
	used  []int
	calls []Call
}
type obj = map[string]any

func New(rules []Rule) (*Server, error) {
	if len(rules) == 0 {
		return nil, fmt.Errorf("expected response rules")
	}
	for i, r := range rules {
		if len(r.Replies) == 0 || !slices.Contains([]string{"", "responses", "messages", "gemini"}, r.API) {
			return nil, fmt.Errorf("invalid rule %d", i+1)
		}
		for _, p := range r.Replies {
			switch {
			case p.DelayMS < 0 || p.DelayMS > 60000 || p.RetryAfter < 0:
				return nil, fmt.Errorf("invalid delay in rule %d", i+1)
			case p.Status != 0 && (p.Status < 400 || p.Status > 599 || p.Fault != ""):
				return nil, fmt.Errorf("expected one HTTP error or transport fault in rule %d", i+1)
			case !slices.Contains([]string{"", "disconnect", "truncate", "abort-stream", "stall"}, p.Fault):
				return nil, fmt.Errorf("invalid fault in rule %d", i+1)
			case p.Tool != nil && p.Tool.Name == "", p.Stop != "" && p.Stop != "length":
				return nil, fmt.Errorf("invalid tool or stop in rule %d", i+1)
			}
		}
	}
	return &Server{rules: rules, used: make([]int, len(rules)), calls: []Call{}}, nil
}
func (s *Server) Calls() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.calls)
}

func (s *Server) selectReply(c Call, input string) (Call, Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.ID = len(s.calls) + 1
	c.Status = 409
	var p Reply
	for i, r := range s.rules {
		if r.API != "" && r.API != c.API || r.Model != "" && r.Model != c.Model || r.ToolResult && !c.ToolResult || !strings.Contains(input, r.Contains) {
			continue
		}
		c.Rule = i + 1
		j := s.used[i]
		if j >= len(r.Replies) && !r.RepeatLast {
			break
		}
		p = r.Replies[min(j, len(r.Replies)-1)]
		s.used[i]++
		c.Fault = p.Fault
		c.Status = p.Status
		if c.Status == 0 {
			c.Status = 200
		}
		if c.Fault == "disconnect" || c.Fault == "stall" {
			c.Status = 0
		}
		break
	}
	s.calls = append(s.calls, c)
	return c, p
}

func jsonReply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Check the protocol envelope. Text quoting a tool result must not trigger
// the follow-up rule. Codex includes previous completed turns in its input.
func toolResult(api string, raw json.RawMessage) bool {
	switch api {
	case "responses":
		var items []struct{ Type string }
		return json.Unmarshal(raw, &items) == nil && len(items) > 0 && items[len(items)-1].Type == "function_call_output"
	case "messages":
		var msg struct{ Content []struct{ Type string } }
		if json.Unmarshal(raw, &msg) == nil {
			for _, block := range msg.Content {
				if block.Type == "tool_result" {
					return true
				}
			}
		}
	case "gemini":
		var msg struct {
			Parts []struct{ FunctionResponse *obj }
		}
		if json.Unmarshal(raw, &msg) == nil {
			for _, part := range msg.Parts {
				if part.FunctionResponse != nil {
					return true
				}
			}
		}
	}
	return false
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if r.Method == "GET" && path == "/_sim/calls" {
		jsonReply(w, 200, s.Calls())
		return
	}
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Model              string
		Stream             bool
		Input              json.RawMessage
		Messages, Contents []json.RawMessage
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20))
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid request", 400)
		return
	}
	c := Call{Model: req.Model, Stream: req.Stream}
	var data json.RawMessage
	switch path {
	case "/v1/responses", "/responses":
		c.API = "responses"
		data = req.Input
	case "/v1/messages", "/v1/messages/count_tokens":
		c.API = "messages"
		// Some clients append system context after the user turn.
		for i := len(req.Messages) - 1; i >= 0; i-- {
			var m struct{ Role string }
			if json.Unmarshal(req.Messages[i], &m) == nil && m.Role != "system" {
				data = req.Messages[i]
				break
			}
		}
	default:
		prefix, target, ok := strings.Cut(path, "/models/")
		model, method, _ := strings.Cut(target, ":")
		if !ok || !slices.Contains([]string{"", "/v1", "/v1beta"}, prefix) || !slices.Contains([]string{"generateContent", "streamGenerateContent", "countTokens"}, method) {
			http.NotFound(w, r)
			return
		}
		c.API = "gemini"
		c.Model = model
		c.Stream = method == "streamGenerateContent"
		if len(req.Contents) > 0 {
			data = req.Contents[len(req.Contents)-1]
		}
	}
	if c.Model == "" || len(data) == 0 || string(data) == "null" {
		http.Error(w, "missing model or input", 400)
		return
	}
	if path == "/v1/messages/count_tokens" {
		jsonReply(w, 200, obj{"input_tokens": max(1, len(data)/4)})
		return
	}
	if strings.HasSuffix(path, ":countTokens") {
		jsonReply(w, 200, obj{"totalTokens": max(1, len(data)/4)})
		return
	}
	input := string(data)
	c.ToolResult = toolResult(c.API, data)
	c, p := s.selectReply(c, input)
	w.Header().Set("X-Request-Id", fmt.Sprintf("sim-%d", c.ID))
	if p.Fault == "stall" {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Minute):
		}
		panic(http.ErrAbortHandler)
	}
	if p.DelayMS > 0 {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(time.Duration(p.DelayMS) * time.Millisecond):
		}
	}
	if p.Fault == "disconnect" {
		panic(http.ErrAbortHandler)
	}
	if c.Status != 200 {
		if p.RetryAfter > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(p.RetryAfter))
		}
		kind := "api_error"
		code := "INTERNAL"
		message := "scripted failure"
		if c.Status == 429 {
			kind = "rate_limit_error"
			code = "RESOURCE_EXHAUSTED"
		}
		if c.Status == 409 {
			message = "unmatched or exhausted simulator rule"
		}
		switch c.API {
		case "gemini":
			jsonReply(w, c.Status, obj{"error": obj{"code": c.Status, "status": code, "message": message}})
		case "messages":
			jsonReply(w, c.Status, obj{"type": "error", "error": obj{"type": kind, "message": message}})
		default:
			jsonReply(w, c.Status, obj{"error": obj{"type": kind, "message": message, "code": kind}})
		}
		return
	}
	chunks := p.Chunks
	if len(chunks) == 0 && p.Tool == nil || p.Text != "" {
		chunks = append([]string{p.Text}, chunks...)
	}
	if p.Tool != nil {
		tool := *p.Tool
		if tool.ID == "" {
			tool.ID = fmt.Sprintf("call_%d", c.ID)
		}
		if tool.Input == nil {
			tool.Input = obj{}
		}
		p.Tool = &tool
	}
	stream := events{w: w, cut: p.Fault == "truncate" || p.Fault == "abort-stream"}
	if c.Stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
	}
	switch c.API {
	case "responses":
		stream.responses(c, p, chunks)
	case "messages":
		stream.messages(c, p, chunks)
	case "gemini":
		stream.gemini(c, p, chunks, r.URL.Query().Get("alt") == "sse")
	}
	if p.Fault == "abort-stream" {
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}
}

type events struct {
	w   http.ResponseWriter
	seq int
	cut bool
}

func (e *events) send(name string, data obj) {
	if name != "" {
		data["type"] = name
		if strings.HasPrefix(name, "response.") {
			data["sequence_number"] = e.seq
			e.seq++
		}
		fmt.Fprintf(e.w, "event: %s\n", name)
	}
	raw, _ := json.Marshal(data)
	fmt.Fprintf(e.w, "data: %s\n\n", raw)
	_ = http.NewResponseController(e.w).Flush()
}
func (e *events) json(data obj) {
	if e.cut {
		fmt.Fprint(e.w, "{")
		return
	}
	jsonReply(e.w, 200, data)
}
