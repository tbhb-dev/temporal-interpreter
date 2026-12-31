package simllm_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/tbhb-dev/simllm"
)

const responses = `{"model":"sim","input":"issue #7"}`
const messages = `{"model":"sim","messages":[{"role":"user","content":"issue #7"}]}`
const gemini = `{"contents":[{"role":"user","parts":[{"text":"issue #7"}]}]}`
const gen = "/v1beta/models/sim:generateContent"
const stream = "/v1beta/models/sim:streamGenerateContent?alt=sse"

func post(s *simllm.Server, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer do-not-log")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	return rec
}
func server(t *testing.T, rules ...simllm.Rule) *simllm.Server {
	t.Helper()
	s, err := simllm.New(rules)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
func TestStreams(t *testing.T) {
	for _, tc := range []struct{ path, body, first, delta, stop string }{
		{"/v1/responses", responses, "response.created", "response.output_text.delta", "response.completed"},
		{"/v1/messages", messages, "message_start", "content_block_delta", "message_stop"},
		{stream, gemini, "candidates", "parts", "STOP"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s := server(t, simllm.Rule{Model: "sim", Contains: "issue #7", Replies: []simllm.Reply{{Chunks: []string{"part one", "part two"}}, {Text: "unfinished", Fault: "truncate"}}})
			body := strings.Replace(tc.body, "{", `{"stream":true,`, 1)
			rec := post(s, tc.path, body)
			if rec.Code != 200 || !rec.Flushed || rec.Header().Get("Content-Type") != "text/event-stream" {
				t.Fatal(rec)
			}
			raw := rec.Body.String()
			if !strings.Contains(raw, tc.first) || !strings.Contains(raw, tc.delta) || !strings.Contains(raw, tc.stop) || strings.Index(raw, "part one") >= strings.Index(raw, "part two") {
				t.Fatal(raw)
			}
			n := 0
			for _, line := range strings.Split(raw, "\n") {
				if !strings.HasPrefix(line, "data: ") {
					continue
				}
				var event map[string]any
				if err := json.Unmarshal([]byte(line[6:]), &event); err != nil {
					t.Fatal(err)
				}
				if tc.path == "/v1/responses" && event["sequence_number"] != float64(n) {
					t.Fatal(event)
				}
				n++
			}
			if n < 2 {
				t.Fatal(raw)
			}
			cut := post(s, tc.path, body).Body.String()
			if !strings.Contains(cut, "unfinished") || strings.Contains(cut, tc.stop) {
				t.Fatal(cut)
			}
			if post(s, tc.path, body).Code != 409 {
				t.Fatal("unexpected unscripted success")
			}
		})
	}
}
func TestToolTurns(t *testing.T) {
	for _, tc := range []struct{ path, body, kind, result string }{
		{"/v1/responses", responses, "function_call", `{"model":"sim","input":[{"type":"function_call_output","call_id":"call_7","output":"ok"}]}`},
		{"/v1/messages", messages, "tool_use", `{"model":"sim","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_7","content":"ok"}]}]}`},
		{gen, gemini, "functionCall", `{"contents":[{"parts":[{"functionResponse":{"id":"call_7","name":"lookup","response":{"result":"ok"}}}]}]}`},
	} {
		s := server(t, simllm.Rule{ToolResult: true, Replies: []simllm.Reply{{Text: "received"}}}, simllm.Rule{Replies: []simllm.Reply{{Tool: &simllm.Tool{ID: "call_7", Name: "lookup", Input: map[string]any{"n": 7}}}}})
		raw := post(s, tc.path, tc.body).Body.String()
		if !json.Valid([]byte(raw)) || !strings.Contains(raw, tc.kind) || !strings.Contains(raw, "call_7") {
			t.Fatal(raw)
		}
		if !strings.Contains(post(s, tc.path, tc.result).Body.String(), "received") {
			t.Fatal(s.Calls())
		}
		log, _ := json.Marshal(s.Calls())
		if strings.Contains(string(log), "do-not-log") || strings.Contains(string(log), "issue #7") {
			t.Fatal("sensitive call log")
		}
	}
}
func TestFaultsAndCounts(t *testing.T) {
	s := server(t, simllm.Rule{Replies: []simllm.Reply{{Status: 429, RetryAfter: 3}, {Fault: "disconnect"}, {Text: "done"}}, RepeatLast: true})
	if post(s, "/v1/messages/count_tokens", messages).Code != 200 || post(s, "/v1beta/models/sim:countTokens", gemini).Code != 200 || len(s.Calls()) != 0 {
		t.Fatal("count consumed a turn")
	}
	rec := post(s, "/v1/messages", messages)
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "3" || !strings.Contains(rec.Body.String(), "rate_limit_error") {
		t.Fatal(rec)
	}
	svc := httptest.NewServer(s)
	defer svc.Close()
	if _, err := http.Post(svc.URL+"/v1/responses", "application/json", strings.NewReader(responses)); err == nil {
		t.Fatal("expected disconnect")
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !strings.Contains(post(s, gen, gemini).Body.String(), "done") {
				t.Error("missing response")
			}
		}()
	}
	wg.Wait()
	for i, c := range s.Calls() {
		if c.ID != i+1 {
			t.Fatal(fmt.Sprint(c))
		}
	}
}

func TestRetryScript(t *testing.T) {
	data, err := os.ReadFile("examples/retry.json")
	if err != nil {
		t.Fatal(err)
	}
	var rules []simllm.Rule
	if err := json.Unmarshal(data, &rules); err != nil {
		t.Fatal(err)
	}
	s := server(t, rules...)
	log := httptest.NewRecorder()
	s.ServeHTTP(log, httptest.NewRequest("GET", "/_sim/calls", nil))
	if strings.TrimSpace(log.Body.String()) != "[]" {
		t.Fatal(log.Body.String())
	}
	for i, want := range []int{429, 200, 409} {
		if post(s, "/v1/messages", messages).Code != 200 {
			t.Fatal("background request consumed a retry")
		}
		got := post(s, "/v1/responses", `{"model":"sim","input":"retry-demo"}`)
		if got.Code != want || want == 200 && !strings.Contains(got.Body.String(), "OFFLINE_SIM_OK") {
			t.Fatalf("request %d got %d %s", i, got.Code, got.Body.String())
		}
	}
}

func TestResponsesNamespace(t *testing.T) {
	s := server(t, simllm.Rule{RepeatLast: true, Replies: []simllm.Reply{{Tool: &simllm.Tool{Namespace: "mcp__probe", Name: "receipt"}}}})
	for _, streaming := range []bool{false, true} {
		body := fmt.Sprintf(`{"model":"sim","input":"probe","stream":%t}`, streaming)
		raw := post(s, "/v1/responses", body).Body.String()
		if !strings.Contains(raw, `"name":"receipt"`) || strings.Count(raw, `"namespace":"mcp__probe"`) != strings.Count(raw, `"type":"function_call"`) {
			t.Fatal(raw)
		}
	}
}

func TestTrailingSystemContext(t *testing.T) {
	s := server(t, simllm.Rule{Contains: "match", ToolResult: true, Replies: []simllm.Reply{{Text: "done"}}})
	for _, body := range []string{
		`[{"role":"system","content":"match"}]`,
		`[{"role":"user","content":[{"type":"tool_result","content":"match"}]},{"role":"user","content":"other"}]`,
	} {
		if post(s, "/v1/messages", `{"model":"sim","messages":`+body+"}").Code == 200 {
			t.Fatal("matched stale or system context")
		}
	}
	body := `{"model":"sim","messages":[{"role":"user","content":[{"type":"tool_result","content":"match"}]},{"role":"system","content":"context"}]}`
	if post(s, "/v1/messages", body).Code != 200 {
		t.Fatal(s.Calls())
	}
}

func TestEarlyStreamEnd(t *testing.T) {
	for _, tc := range []struct{ path, body, terminal string }{
		{"/v1/responses", responses, "response.completed"},
		{"/v1/messages", messages, "message_stop"},
		{stream, gemini, "finishReason"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			s := server(t, simllm.Rule{Replies: []simllm.Reply{
				{Text: "prefix", Fault: "truncate"},
				{Text: "prefix", Fault: "abort-stream"},
			}})
			srv := httptest.NewServer(s)
			defer srv.Close()
			for _, abort := range []bool{false, true} {
				resp, err := srv.Client().Post(srv.URL+tc.path, "application/json", strings.NewReader(strings.Replace(tc.body, "{", `{"stream":true,`, 1)))
				if err != nil {
					t.Fatal(err)
				}
				b, err := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != 200 || (err != nil) != abort || !strings.Contains(string(b), "prefix") || strings.Contains(string(b), tc.terminal) {
					t.Fatalf("abort=%t status=%d err=%v body=%s", abort, resp.StatusCode, err, b)
				}
			}
		})
	}
}
