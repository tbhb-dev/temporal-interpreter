package runtime

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

//go:embed agent.sb
var profile string

func executable(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(path)
}
func sandbox(ctx context.Context, provider, work, scratch, prompt string) (*exec.Cmd, error) {
	adapters, err := filepath.Abs("agents/node_modules")
	if err != nil {
		return nil, err
	}
	node, err := executable("node")
	if err != nil {
		return nil, err
	}
	var name string
	var args []string
	switch provider {
	case "local-acp":
		name = node
		args = []string{filepath.Join(adapters, "..", "local.mjs")}
	case "codex-acp", "claude-acp":
		pkg := "codex-acp"
		if provider == "claude-acp" {
			pkg = "claude-agent-acp"
		}
		name = node
		args = []string{filepath.Join(adapters, "@agentclientprotocol", pkg, "dist/index.js")}
	case "agy-acp":
		name = "agy"
		args = []string{"acp"}
	case "codex":
		name = "codex"
		args = []string{"exec", "--ephemeral", "--sandbox", "read-only", prompt}
	case "claude":
		name = "claude"
		args = []string{"-p", "--tools", "", "--output-format", "text", prompt}
	case "agy":
		name = "agy"
		args = []string{"--mode", "plan", "-p", prompt}
	default:
		return nil, fmt.Errorf("unknown provider")
	}
	bin, err := executable(name)
	if err != nil {
		return nil, err
	}
	scratch, err = filepath.Abs(scratch)
	if err != nil {
		return nil, err
	}
	scratch, err = filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, err
	}
	key, err := os.ReadFile(".local/broker.key")
	if err != nil {
		return nil, fmt.Errorf("start the issue broker first")
	}
	params := []string{"-D", "WORK=" + work, "-D", "SCRATCH=" + scratch, "-D", "ADAPTERS=" + filepath.Dir(adapters), "-D", "NODE=" + node, "-D", "BINARY=" + bin, "-p", profile, bin}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(params, args...)...)
	cmd.Dir = work
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = []string{"HOME=" + scratch, "TMPDIR=" + scratch, "LANG=en_US.UTF-8", "PATH=" + filepath.Dir(node) + ":/usr/bin:/bin", "GITHUB_BROKER=http://127.0.0.1:8092", "BROKER_TOKEN=" + string(key)}
	return cmd, nil
}

//go:embed codex-review.sb
var codexProfile string

// The adapter authenticates natively. No provider credential enters the
// interpreter, prompt, worktree, broker, or child environment.
func codexReview(ctx context.Context, work, scratch string) (*exec.Cmd, error) {
	node, err := executable("node")
	if err != nil {
		return nil, err
	}
	codex, err := executable("codex")
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	native := filepath.Join(home, ".codex")
	adapters, err := filepath.Abs("agents/node_modules")
	if err != nil {
		return nil, err
	}
	scratch, err = filepath.Abs(scratch)
	if err != nil {
		return nil, err
	}
	scratch, err = filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, err
	}
	// Give the ephemeral Codex home native login access without importing
	// personal config, provider integrations, skills or previous conversations.
	if err = os.Symlink(filepath.Join(native, "auth.json"), filepath.Join(scratch, "auth.json")); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", "-D", "WORK="+work, "-D", "SCRATCH="+scratch, "-D", "ADAPTERS="+adapters, "-D", "NODE="+node, "-D", "CODEX="+codex, "-D", "NATIVE="+native, "-p", codexProfile, node, filepath.Join(adapters, "@agentclientprotocol/codex-acp/dist/index.js"))
	cmd.Dir = work
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = []string{"HOME=" + scratch, "TMPDIR=" + scratch, "LANG=en_US.UTF-8", "PATH=/usr/bin:/bin", "CODEX_PATH=" + codex, "CODEX_HOME=" + scratch, "CODEX_SQLITE_HOME=" + scratch, "INITIAL_AGENT_MODE=read-only", "NO_BROWSER=1", "SSL_CERT_FILE=/etc/ssl/cert.pem", "CODEX_ACP_PROMPT_SUGGESTIONS=false", `CODEX_CONFIG={"sandbox_mode":"read-only","approval_policy":"never","web_search":"disabled","model_reasoning_effort":"low"}`}
	return cmd, nil
}
