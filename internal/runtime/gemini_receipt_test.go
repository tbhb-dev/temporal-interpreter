package runtime

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Experiment only. Observe the local Gemini response as it leaves the simulator.
// Never consult the fault script or the harness exit code to infer completion.
// One observer per disposable review, with the foreground model pinned.
type geminiObserver struct {
	next      http.Handler
	mu        sync.Mutex
	requests  int
	completed []exchange
	decisions []exchange
	expected  string
}

// Capture input and output together, even when several requests overlap.
// Retain only the synthetic input fingerprint and diagnostic lengths.
type exchange struct {
	output         string
	hash           [32]byte
	bytes, matched int
}

const reviewStart = "REVIEW731 "
const reviewEnd = " END731"

func observeInput(r *http.Request, expected string) exchange {
	if expected == "" {
		return exchange{}
	}
	body, err := io.ReadAll(r.Body)
	r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	var req struct {
		Contents []struct {
			Role  string
			Parts []struct{ Text string }
		}
	}
	if err != nil || json.Unmarshal(body, &req) != nil || len(req.Contents) == 0 {
		return exchange{}
	}
	last := req.Contents[len(req.Contents)-1]
	if last.Role != "user" {
		return exchange{}
	}
	var found exchange
	for _, part := range last.Parts {
		_, tail, ok := strings.Cut(part.Text, reviewStart)
		if !ok {
			continue
		}
		if found.bytes > 0 || strings.Contains(tail, reviewStart) {
			return exchange{}
		}
		text := reviewStart + tail
		if before, _, ok := strings.Cut(text, reviewEnd); ok {
			text = before + reviewEnd
		}
		found.bytes = len(text)
		found.hash = sha256.Sum256([]byte(text))
		for found.matched < min(len(expected), len(text)) && text[found.matched] == expected[found.matched] {
			found.matched++
		}
	}
	return found
}

type observedStream struct {
	http.ResponseWriter
	data bytes.Buffer
}

func (w *observedStream) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *observedStream) Write(p []byte) (int, error) {
	n, err := w.ResponseWriter.Write(p)
	w.data.Write(p[:n])
	return n, err
}

const reviewModel = "gemini-4-neon"

func (o *geminiObserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/models/"+reviewModel+":streamGenerateContent") || r.URL.Query().Get("alt") != "sse" {
		o.next.ServeHTTP(w, r)
		return
	}
	// Count before dispatch so even aborted streams leave evidence.
	o.mu.Lock()
	o.requests++
	o.mu.Unlock()
	pair := observeInput(r, o.expected)
	stream := &observedStream{ResponseWriter: w}
	o.next.ServeHTTP(stream, r) // An aborted connection never gets a receipt.
	o.mu.Lock()
	defer o.mu.Unlock()
	if output, ok := geminiCompletion(stream.data.Bytes()); ok {
		pair.output = output
		o.completed = append(o.completed, pair)
	} else if output, ok := toolDecision(stream.data.Bytes()); ok {
		pair.output = output
		o.decisions = append(o.decisions, pair)
	}
}

func (o *geminiObserver) confirms(text string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.completed) == 1 && o.completed[0].output == text
}

func (o *geminiObserver) confirmsTurn(prompt, output string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.completed) == 1 && o.completed[0].output == output && o.completed[0].hash == sha256.Sum256([]byte(prompt))
}

// Only the simulator's single-candidate, text-only SSE subset. A STOP on a
// different response or a prefix of the claimed verdict is insufficient.
func geminiCompletion(data []byte) (string, bool) {
	var text strings.Builder
	lines := bufio.NewScanner(bytes.NewReader(data))
	stopped := false
	for lines.Scan() {
		line := lines.Text()
		if line == "" {
			continue
		}
		raw, ok := strings.CutPrefix(line, "data: ")
		var event struct {
			Candidates []struct {
				FinishReason string
				Content      struct{ Parts []struct{ Text *string } }
			}
		}
		if stopped || !ok || json.Unmarshal([]byte(raw), &event) != nil || len(event.Candidates) != 1 {
			return "", false
		}
		c := event.Candidates[0]
		for _, part := range c.Content.Parts {
			if part.Text == nil {
				return "", false
			}
			text.WriteString(*part.Text)
		}
		if c.FinishReason != "" {
			if c.FinishReason != "STOP" {
				return "", false
			}
			stopped = true
		}
	}
	return text.String(), stopped && lines.Err() == nil && text.Len() > 0
}

func TestGeminiCompletion(t *testing.T) {
	const prefix = "data: " + `{"candidates":[{"content":{"parts":[{"text":"first"}]}}]}` + "\n\n"
	const stop = "data: " + `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"last"}]}}]}` + "\n\n"
	if text, ok := geminiCompletion([]byte(prefix + stop)); !ok || text != "firstlast" {
		t.Fatal(text, ok)
	}
	for _, bad := range []string{prefix, prefix + "data: {", stop + prefix, strings.Replace(stop, "STOP", "MAX_TOKENS", 1)} {
		if _, ok := geminiCompletion([]byte(bad)); ok {
			t.Fatalf("accepted %q", bad)
		}
	}
}

// Only a single, complete decision call from the simulated Gemini stream.
// The later text summary has its own finish event and cannot certify the file.
func toolDecision(data []byte) (string, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "data: ")
	var event struct {
		Candidates []struct {
			FinishReason string
			Content      struct {
				Parts []struct {
					FunctionCall struct {
						Name string
						Args struct {
							ServerName, ToolName string
							Arguments            struct{ Decision string }
						}
					}
				}
			}
		}
	}
	if !ok || json.Unmarshal([]byte(raw), &event) != nil || len(event.Candidates) != 1 {
		return "", false
	}
	c := event.Candidates[0]
	if c.FinishReason != "STOP" || len(c.Content.Parts) != 1 {
		return "", false
	}
	call := c.Content.Parts[0].FunctionCall
	args := call.Args
	return args.Arguments.Decision, call.Name == "call_mcp_tool" && args.ServerName == "probe" && args.ToolName == "receipt" && args.Arguments.Decision != ""
}

type decisionTurn struct {
	Attempt string `json:"attempt"`
	Output  int    `json:"output"`
	Patch   string `json:"patch"`
}

func (o *geminiObserver) confirmsFile(turn decisionTurn, prompt, file string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.decisions) != 1 || o.decisions[0].hash != sha256.Sum256([]byte(prompt)) || o.decisions[0].output != file {
		return false
	}
	var draft struct {
		decisionTurn
		Verdict string `json:"verdict"`
	}
	return json.Unmarshal([]byte(file), &draft) == nil && draft.decisionTurn == turn && (draft.Verdict == "approve" || draft.Verdict == "changes")
}

func TestToolDecision(t *testing.T) {
	const frame = `data: {"candidates":[{"finishReason":"STOP","content":{"parts":[{"functionCall":{"name":"call_mcp_tool","args":{"ServerName":"probe","ToolName":"receipt","Arguments":{"decision":"draft"}}}}]}}]}`
	if output, ok := toolDecision([]byte(frame)); !ok || output != "draft" {
		t.Fatal(output, ok)
	}
	for _, bad := range []string{strings.Replace(frame, `"finishReason":"STOP",`, "", 1), strings.Replace(frame, "STOP", "MAX_TOKENS", 1), strings.Replace(frame, "receipt", "other", 1), frame + "\n" + frame} {
		if _, ok := toolDecision([]byte(bad)); ok {
			t.Fatal("accepted incomplete or ambiguous call")
		}
	}
}

// Even if a harness invoked the tool from a truncated stream, a later
// successful summary cannot establish completion of that earlier call.
func TestDecisionThenSummary(t *testing.T) {
	const file = `{"attempt":"a","output":2,"patch":"p","verdict":"approve"}`
	const prompt = reviewStart + "trial" + reviewEnd
	turn := decisionTurn{"a", 2, "p"}
	for _, complete := range []bool{false, true} {
		observer := &geminiObserver{expected: prompt}
		send := func(part any, stop bool) {
			t.Helper()
			candidate := map[string]any{"content": map[string]any{"parts": []any{part}}}
			if stop {
				candidate["finishReason"] = "STOP"
			}
			raw, err := json.Marshal(map[string]any{"candidates": []any{candidate}})
			if err != nil {
				t.Fatal(err)
			}
			observer.next = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Write(append([]byte("data: "), raw...))
			})
			req := httptest.NewRequest("POST", "/models/"+reviewModel+":streamGenerateContent?alt=sse", strings.NewReader(`{"contents":[{"role":"user","parts":[{"text":"`+prompt+`"}]}]}`))
			observer.ServeHTTP(httptest.NewRecorder(), req)
		}
		send(map[string]any{"functionCall": map[string]any{"name": "call_mcp_tool", "args": map[string]any{
			"ServerName": "probe", "ToolName": "receipt", "Arguments": map[string]string{"decision": file},
		}}}, complete)
		send(map[string]string{"text": "done"}, true)
		if !observer.confirms("done") || observer.confirmsFile(turn, prompt, file) != complete {
			t.Fatal("attributed verdict to the wrong call")
		}
	}
}
