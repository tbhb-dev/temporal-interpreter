package runtime

import (
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/tbhb-dev/simllm"
)

// The attempt, numbered turn and patch digest are inside the measured
// bytes. A complete response alone cannot establish which input arrived.
func TestAgyReviewInput(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" {
		t.Skip("requires sandboxed agy")
	}
	for _, tc := range []struct {
		n    int
		fill string
	}{{1024, "x"}, {191000, "x"}, {191500, "x"}, {192000, "x"}, {220000, "x"}, {220000, "界"}} {
		t.Run(fmt.Sprintf("%d-%d", tc.n, len(tc.fill)), func(t *testing.T) {
			header := reviewStart + "attempt=7 turn=2 patch="
			n := tc.n - len(header) - 64 - 1 - len(reviewEnd)
			patch := strings.Repeat(tc.fill, n/len(tc.fill)) + strings.Repeat(".", n%len(tc.fill))
			prompt := fmt.Sprintf("%s%x\n%s%s", header, sha256.Sum256([]byte(patch)), patch, reviewEnd)
			fake := providerServer(t, []simllm.Rule{
				{Model: reviewModel, Contains: reviewStart, Replies: []simllm.Reply{{Text: earlyVerdict}}},
				{RepeatLast: true, Replies: []simllm.Reply{{Text: "aux"}}},
			})
			observer := &geminiObserver{next: fake, expected: prompt}
			status, answer := agyResult(t, runHarness(t, "agy", "stream-json", prompt, observer))
			if status != "SUCCESS" || answer != earlyVerdict || !observer.confirms(answer) {
				t.Fatal("missing control verdict")
			}
			accepted := observer.confirmsTurn(prompt, answer)
			observer.mu.Lock()
			seen := observer.completed[0]
			observer.mu.Unlock()
			t.Logf("sent=%d observed=%d identicalPrefix=%d status=%s accepted=%t", len(prompt), seen.bytes, seen.matched, status, accepted)
			if seen.matched == 0 || accepted != (seen.matched == len(prompt) && seen.bytes == len(prompt)) {
				t.Fatal("input evidence mismatch")
			}
			if tc.n == 1024 && !accepted {
				t.Fatal("small control changed")
			}
			for _, changed := range []string{"attempt=7", "turn=2", "patch="} {
				if observer.confirmsTurn(strings.Replace(prompt, changed, changed+"0", 1), answer) {
					t.Fatal("accepted stale receipt", changed)
				}
			}
		})
	}
}

func TestAgyToolDecision(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" {
		t.Skip("requires sandboxed agy")
	}
	patch := "synthetic diff 731"
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(patch)))
	prompt := reviewStart + "attempt=trial7 output=2 patch=" + digest + "\n" + patch + reviewEnd
	turn := decisionTurn{"trial7", 2, digest}
	draft := fmt.Sprintf(`{"attempt":"trial7","output":2,"patch":%q,"verdict":"approve"}`, digest)
	tool := &simllm.Tool{Name: "call_mcp_tool", Input: map[string]any{"ServerName": "probe", "ToolName": "receipt", "Arguments": map[string]any{"decision": draft}}}
	fake := providerServer(t, []simllm.Rule{
		{ToolResult: true, Contains: "RECEIPT_7391", Replies: []simllm.Reply{{Text: "done"}}},
		{Model: reviewModel, Contains: reviewStart, Replies: []simllm.Reply{{Tool: tool}}},
		{RepeatLast: true, Replies: []simllm.Reply{{Text: "aux"}}},
	})
	observer := &geminiObserver{next: fake, expected: prompt}
	file := runHarness(t, "agy", "decision", prompt, observer)
	if file != draft || !observer.confirmsFile(turn, prompt, file) || !observer.confirms("done") {
		t.Fatal("missing completed decision or summary")
	}
	for _, other := range []decisionTurn{{"trial6", 2, digest}, {"trial7", 1, digest}, {"trial7", 2, "other"}} {
		if observer.confirmsFile(other, prompt, file) {
			t.Fatal("accepted a different attempt, output or patch")
		}
	}
	if observer.confirmsFile(turn, prompt, file+" ") {
		t.Fatal("accepted altered file")
	}
}
