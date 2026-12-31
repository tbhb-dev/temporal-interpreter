package runtime

import (
	"bytes"
	"context"
	"fmt"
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
		for _, mode := range []string{"headless", "acp"} {
			t.Run(name+"/"+mode, func(t *testing.T) { testProvider(t, name, mode) })
		}
	}
}

func testProvider(t *testing.T, name, mode string) {
	const marker = "MODEL_SIM_37_OK"
	const prompt = "Reply with only the word pineapple."
	fake, err := simllm.New([]simllm.Rule{{RepeatLast: true, Replies: []simllm.Reply{{Chunks: []string{"MODEL_", "SIM_37_OK"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(fake)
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
stream_max_retries = 0
`, catalog, srv.URL)
		if err = os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		args = []string{binary, "exec", "--skip-git-repo-check", "--ephemeral", "--sandbox", "read-only", prompt}
	case "claude":
		pkg = "claude-agent-acp"
		env = append(env, "ANTHROPIC_BASE_URL="+srv.URL, "ANTHROPIC_API_KEY=fixture", "CLAUDE_CODE_EXECUTABLE="+binary, "CLAUDE_CONFIG_DIR="+home, "CLAUDE_CODE_TMPDIR="+home, "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
		args = []string{binary, "-p", "--tools", "", "--output-format", "text", "--no-session-persistence", prompt}
	case "agy":
		policy += `(allow network-bind network-inbound (local tcp "localhost:*"))`
		env = append(env, "GEMINI_API_KEY=fixture", "GOOGLE_GEMINI_BASE_URL="+srv.URL)
		folder := filepath.Join(home, ".gemini", "antigravity-cli")
		if err = os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(folder, "settings.json"), []byte(`{"modelProvider":"gemini"}`), 0600); err != nil {
			t.Fatal(err)
		}
		args = []string{binary, "--no-server", "--mode", "plan", "-p", prompt}
	}
	if mode == "acp" {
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
	cmd.Dir = work
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	var text string
	if mode == "acp" {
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
	calls := fake.Calls()
	if err != nil || strings.TrimSpace(text) != marker || len(calls) == 0 {
		t.Fatalf("output=%q err=%v calls=%v stderr=%.500s", text, err, calls, stderr.String())
	}
	t.Logf("harness returned marker via %v", calls)
}
