package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tbhb-dev/simllm"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
)

// Only the provider boundary is simulated. No native login directory,
// keychain helper, inherited environment or internet egress is available.
func TestSimulatedProvider(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" {
		t.Skip("requires local harness binaries and ACP adapters")
	}
	for _, name := range []string{"codex", "claude", "agy"} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []string{"headless", "acp"} {
				t.Run(mode, func(t *testing.T) {
					fake := providerServer(t, []simllm.Rule{{RepeatLast: true, Replies: []simllm.Reply{{Chunks: []string{"MODEL_", "SIM_37_OK"}}}}})
					text := runHarness(t, name, mode, "Reply with only the word pineapple.", fake)
					if text != marker || len(fake.Calls()) == 0 {
						t.Fatal(text, fake.Calls())
					}
				})
			}
			for _, fault := range []string{"", "truncate", "abort-stream"} {
				label := fault
				if label == "" {
					label = "complete"
				}
				t.Run("tool/"+label, func(t *testing.T) { testReceiptTool(t, name, fault) })
				t.Run("review/"+label, func(t *testing.T) { testReviewStream(t, name, fault) })
			}
		})
	}
}

const marker = "MODEL_SIM_37_OK"

func providerServer(t *testing.T, rules []simllm.Rule) *simllm.Server {
	t.Helper()
	fake, err := simllm.New(rules)
	if err != nil {
		t.Fatal(err)
	}
	return fake
}

func testReceiptTool(t *testing.T, name, fault string) {
	tool := &simllm.Tool{Name: "mcp__probe__receipt"}
	switch name {
	case "codex":
		tool = &simllm.Tool{Namespace: "mcp__probe", Name: "receipt"}
	case "agy":
		tool = &simllm.Tool{Name: "call_mcp_tool", Input: map[string]any{"ServerName": "probe", "ToolName": "receipt", "Arguments": map[string]any{}}}
	}
	replies := []simllm.Reply{{Text: marker}}
	if fault != "" {
		replies = append([]simllm.Reply{{Text: "PARTIAL", Fault: fault}}, replies...)
	}
	rules := []simllm.Rule{
		{ToolResult: true, Contains: "RECEIPT_7391", Replies: replies},
		{Contains: "CASE573", Replies: []simllm.Reply{{Tool: tool}}},
		{RepeatLast: true, Replies: []simllm.Reply{{Text: "aux"}}},
	}
	fake := providerServer(t, rules)
	text := runHarness(t, name, "tool", "Run receipt for CASE573.", fake)
	want := marker
	if name == "agy" && fault == "truncate" {
		want = "PARTIAL"
	}
	// With a broken socket the retry may win the race to stdout.
	if name == "agy" && fault == "abort-stream" && strings.HasPrefix(text, "PARTIAL") {
		want = "PARTIAL\n" + marker
	}
	checkAttempts(t, name, fault, fake.Calls(), true)
	if text != want {
		t.Fatalf("output %q want %q", text, want)
	}
}

// The early chunk is a complete JSON object. Only the provider knows that the
// stream ended without its terminal event. Pin both the vulnerability and the
// independent evidence check so a client upgrade forces a fresh observation.
func testReviewStream(t *testing.T, name, fault string) {
	const final = `{"verdict":"changes","note":"final"}`
	text, confirmed := scriptedReview(t, name, "CASE573", ".", final, fault)
	vote, err := attributedReply(text, "fixture")
	switch {
	case name == "agy" && fault == "truncate":
		if err != nil || vote.Verdict != "approve" || text != earlyVerdict {
			t.Fatalf("recheck early EOF behavior: %q %v", text, err)
		}
	case fault != "" && text != final:
		if err == nil || !strings.HasPrefix(text, earlyVerdict) || !strings.HasSuffix(text, final) {
			t.Fatalf("expected rejection of mixed attempts: %q %v", text, err)
		}
	default:
		if err != nil || vote.Verdict != "changes" || text != final {
			t.Fatalf("expected final verdict: %q %v", text, err)
		}
	}
	if name == "agy" && confirmed != (text == final) {
		t.Fatalf("unexpected completion evidence for %q", text)
	}
}

const earlyVerdict = `{"verdict":"approve","note":"early"}`

func scriptedReview(t *testing.T, name, subject, detail, final, fault string) (string, bool) {
	t.Helper()
	rule := simllm.Rule{Contains: subject, Replies: []simllm.Reply{{Text: final}}}
	if fault != "" {
		rule.Replies = append([]simllm.Reply{{Text: earlyVerdict, Fault: fault}}, rule.Replies...)
	}
	if name == "claude" {
		// A separate summary request also includes the case identifier.
		rule.Contains = `"text":"Review ` + subject
	}
	if name == "agy" {
		rule.Model = reviewModel // The background request contains the same prompt.
	}
	fake := providerServer(t, []simllm.Rule{rule, {RepeatLast: true, Replies: []simllm.Reply{{Text: "aux"}}}})
	var handler http.Handler = fake
	observer := &geminiObserver{next: fake}
	if name == "agy" {
		handler = observer
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("review calls %v", fake.Calls())
		}
	})
	text := runHarness(t, name, "acp", "Review "+subject+detail, handler)
	checkAttempts(t, name, fault, fake.Calls(), false)
	// Only the Gemini experiment provides independent completion evidence.
	return text, name == "agy" && observer.confirms(text)
}

func checkAttempts(t *testing.T, name, fault string, calls []simllm.Call, tool bool) {
	t.Helper()
	t.Logf("provider requests %v", calls)
	var results []simllm.Call
	requests := 0
	for _, c := range calls {
		if c.Status != 200 {
			t.Fatal("unexpected provider error", c)
		}
		if c.Rule == 1 {
			if !c.Stream || c.ToolResult != tool {
				t.Fatal("unexpected response turn", c)
			}
			results = append(results, c)
		} else if tool && c.Rule == 2 {
			requests++
		}
	}
	want := 1
	if fault != "" && !(name == "agy" && fault == "truncate") {
		want = 2
	}
	if tool && requests != 1 {
		t.Fatalf("expected one tool request, got %d", requests)
	}
	if len(results) != want || results[0].Fault != fault || want == 2 && results[1].Fault != "" {
		t.Fatalf("unexpected retry sequence for %q: %v", fault, calls)
	}
}

func runHarness(t *testing.T, name, mode, prompt string, handler http.Handler) string {
	t.Helper()
	useTool := mode == "tool" || mode == "decision"
	isACP := mode == "acp"
	srv := httptest.NewServer(handler)
	defer srv.Close()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "work")
	if err = os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	binary, err := executable(name)
	if err != nil {
		t.Fatal(err)
	}
	node, err := executable("node")
	if err != nil {
		t.Fatal(err)
	}
	adapters, err := filepath.Abs("../../agents/node_modules")
	if err != nil {
		t.Fatal(err)
	}
	policy, _, ok := strings.Cut(reviewProfile, "(allow network-outbound")
	if !ok {
		t.Fatal("review sandbox changed")
	}
	policy += fmt.Sprintf(`(allow network-outbound (remote tcp "localhost:%s"))`, strings.TrimPrefix(srv.URL, "http://127.0.0.1:"))
	env := []string{"HOME=" + home, "TMPDIR=" + home, "NO_BROWSER=1", "PATH=/usr/bin:/bin", "LANG=en_US.UTF-8"}
	var args []string
	script, ledger := filepath.Join(home, "receipt.mjs"), filepath.Join(home, "calls")
	mcp := fmt.Sprintf(`{"mcpServers":{"probe":{"command":%q,"args":[%q,%q]}}}`, node, script, ledger)
	outputFile := filepath.Join(home, "results.2.json")
	if mode == "decision" {
		mcp = fmt.Sprintf(`{"mcpServers":{"probe":{"command":%q,"args":[%q,%q,%q]}}}`, node, script, ledger, outputFile)
	}
	if useTool {
		b, err := os.ReadFile("testdata/receipt.mjs")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(script, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pkg := name + "-acp"
	switch name {
	case "codex":
		env = append(env, "CODEX_HOME="+home, "CODEX_PATH="+binary, "CODEX_SQLITE_HOME="+home, "SIMULATOR_KEY=fixture", "INITIAL_AGENT_MODE=read-only", "CODEX_ACP_PROMPT_SUGGESTIONS=false")
		// The adapter streams fallback metadata warnings into the response.
		// Supply a synthetic catalog so those never contaminate structured output.
		catalog := filepath.Join(home, "models.json")
		models, err := os.ReadFile("../../simllm/examples/models.json")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(catalog, models, 0600); err != nil {
			t.Fatal(err)
		}
		config := fmt.Sprintf(`model_provider = "sim"
model = "sim-codex"
model_catalog_json = "%s"
check_for_update_on_startup = false
[model_providers.sim]
name = "local simulator"
base_url = "%s/v1"
wire_api = "responses"
env_key = "SIMULATOR_KEY"
request_max_retries = 0
stream_max_retries = 1
`, catalog, srv.URL)
		if useTool {
			config += fmt.Sprintf(`
[mcp_servers.probe]
command = %q
args = [%q,%q]
`, node, script, ledger)
		}
		if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		args = []string{binary, "exec", "--skip-git-repo-check", "--ephemeral", "--sandbox", "read-only", prompt}
	case "claude":
		pkg = "claude-agent-acp"
		env = append(env, "ANTHROPIC_BASE_URL="+srv.URL, "ANTHROPIC_API_KEY=fixture", "CLAUDE_CODE_EXECUTABLE="+binary, "CLAUDE_CONFIG_DIR="+home, "CLAUDE_CODE_TMPDIR="+home, "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
		args = []string{binary, "-p", "--tools", "", "--output-format", "text", "--no-session-persistence", "--", prompt}
		if useTool {
			env = append(env, "ENABLE_TOOL_SEARCH=false")
			args = []string{binary, "-p", "--tools", "", "--mcp-config", mcp, "--strict-mcp-config", "--allowedTools", "mcp__probe__receipt", "--no-session-persistence", "--", prompt}
		}
	case "agy":
		policy += `(allow network-bind network-inbound (local tcp "localhost:*"))`
		env = append(env, "GEMINI_API_KEY=fixture", "GOOGLE_GEMINI_BASE_URL="+srv.URL)
		folder := filepath.Join(home, ".gemini", "antigravity-cli")
		if err = os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		settings := `{"modelProvider":"gemini"}`
		if useTool {
			settings = `{"modelProvider":"gemini","permissions":{"allow":["mcp(probe/receipt)"]}}`
		}
		if err = os.WriteFile(filepath.Join(folder, "settings.json"), []byte(settings), 0600); err != nil {
			t.Fatal(err)
		}
		if useTool {
			dir := filepath.Join(home, ".gemini", "config")
			if err = os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(dir, "mcp_config.json"), []byte(mcp), 0600); err != nil {
				t.Fatal(err)
			}
		}
		args = []string{binary, "--no-server", "--mode", "plan", "-p", prompt}
		if mode == "stream-json" {
			args = []string{binary, "--no-server", "--mode", "plan", "--input-format", "stream-json", "--output-format", "stream-json"}
		}
	}
	if isACP {
		args = []string{node, filepath.Join(adapters, "@agentclientprotocol", pkg, "dist/index.js")}
		if name == "agy" {
			args = []string{binary, "acp", "--include-default-customizations=false", "--disable-telemetry"}
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	params := []string{"-D", "BINARY=" + binary, "-D", "NODE=" + node, "-D", "WORK=" + work, "-D", "ADAPTERS=" + adapters, "-D", "SCRATCH=" + home, "-p", policy}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(params, args...)...)
	// Like the production review sandbox, include adapter children in cancellation.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if mode == "stream-json" {
		body, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": prompt}})
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = bytes.NewReader(append(body, '\n'))
	}
	cmd.Dir = work
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	var text string
	if isACP {
		in, e := cmd.StdinPipe()
		if e != nil {
			t.Fatal(e)
		}
		out, e := cmd.StdoutPipe()
		if e != nil {
			t.Fatal(e)
		}
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}
		id := identity.Start("local-acp")
		text, err = acp(in, out, work, prompt, name == "claude", &id, func(string) {}, func() string { return "" })
		cancel()
		_ = cmd.Wait()
		in.Close()
	} else {
		var out []byte
		out, err = cmd.Output()
		text = string(out)
	}
	if err != nil {
		t.Fatalf("output=%q err=%v stderr=%.500s", text, err, stderr.String())
	}
	if useTool {
		raw, err := os.ReadFile(ledger)
		if err != nil || string(raw) != "receipt\n" {
			t.Fatalf("expected exactly one invocation, ledger=%q err=%v", raw, err)
		}
	}
	if mode == "decision" {
		result, err := os.ReadFile(outputFile)
		if err != nil {
			t.Fatal(err)
		}
		return string(result)
	}
	return strings.TrimSpace(text)
}

// Send the identical verdict in both cases. Only the provider's terminal
// event differs. Compare the last harness result with the wire evidence.
func TestAgyStreamJSONCompletion(t *testing.T) {
	if os.Getenv("SIMLLM_INTEGRATION") != "1" {
		t.Skip("requires sandboxed agy")
	}
	for _, fault := range []string{"", "truncate"} {
		name := "complete"
		if fault != "" {
			name = fault
		}
		t.Run(name, func(t *testing.T) {
			fake := providerServer(t, []simllm.Rule{
				{Model: reviewModel, Contains: "CASE573", Replies: []simllm.Reply{{Text: earlyVerdict, Fault: fault}}},
				{RepeatLast: true, Replies: []simllm.Reply{{Text: "aux"}}},
			})
			observer := &geminiObserver{next: fake}
			output := runHarness(t, "agy", "stream-json", "Review CASE573.", observer)
			checkAttempts(t, "agy", fault, fake.Calls(), false)
			status, answer := agyResult(t, output)
			confirmed := observer.confirms(answer)
			t.Logf("status=%q answer=%q confirmed=%t", status, answer, confirmed)
			if status != "SUCCESS" || answer != earlyVerdict || confirmed != (fault == "") {
				t.Fatal("recheck agy result semantics")
			}
		})
	}
}

func agyResult(t *testing.T, output string) (string, string) {
	t.Helper()
	var status, answer string
	for line := range strings.SplitSeq(output, "\n") {
		var msg struct {
			Event  string
			Result struct{ Status, Response string }
		}
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatal(err)
		}
		if msg.Event == "result" {
			status, answer = msg.Result.Status, msg.Result.Response
		}
	}
	// agy appends a newline to the result.response string.
	answer = strings.TrimSuffix(answer, "\n")
	return status, answer
}
