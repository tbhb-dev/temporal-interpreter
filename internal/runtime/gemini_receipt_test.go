package runtime

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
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
	completed []string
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
	stream := &observedStream{ResponseWriter: w}
	o.next.ServeHTTP(stream, r) // An aborted connection never gets a receipt.
	if output, ok := geminiCompletion(stream.data.Bytes()); ok {
		o.mu.Lock()
		o.completed = append(o.completed, output)
		o.mu.Unlock()
	}
}

func (o *geminiObserver) confirms(text string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.completed) == 1 && o.completed[0] == text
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
