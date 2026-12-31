package runtime

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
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

//go:embed review.sb
var reviewProfile string

// The adapter authenticates natively. No provider credential enters the
// interpreter, prompt, worktree, broker, or child environment.
func reviewSandbox(ctx context.Context, provider, work, scratch string) (*exec.Cmd, error) {
	bin, err := executable(strings.TrimSuffix(provider, "-acp"))
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	// Native agy needs neither the Node executable nor the adapter packages.
	node, adapters := bin, work
	if provider != "agy-acp" {
		node, err = executable("node")
		if err != nil {
			return nil, err
		}
		adapters, err = filepath.Abs("agents/node_modules")
		if err != nil {
			return nil, err
		}
	}
	scratch, err = filepath.Abs(scratch)
	if err != nil {
		return nil, err
	}
	scratch, err = filepath.EvalSymlinks(scratch)
	if err != nil {
		return nil, err
	}
	childHome := scratch
	env := []string{"TMPDIR=" + scratch, "LANG=en_US.UTF-8", "PATH=/usr/bin:/bin", "NO_BROWSER=1", "SSL_CERT_FILE=/etc/ssl/cert.pem"}
	policy := reviewProfile
	var args []string
	var login, link string
	switch provider {
	case "codex-acp":
		login = filepath.Join(home, ".codex/auth.json")
		link = filepath.Join(scratch, "auth.json")
		args = []string{node, filepath.Join(adapters, "@agentclientprotocol/codex-acp/dist/index.js")}
		env = append(env, "CODEX_PATH="+bin, "CODEX_HOME="+scratch, "CODEX_SQLITE_HOME="+scratch, "INITIAL_AGENT_MODE=read-only", "CODEX_ACP_PROMPT_SUGGESTIONS=false", `CODEX_CONFIG={"sandbox_mode":"read-only","approval_policy":"never","web_search":"disabled","model_reasoning_effort":"low"}`)
	case "claude-acp":
		args = []string{node, filepath.Join(adapters, "@agentclientprotocol/claude-agent-acp/dist/index.js")}
		login = filepath.Join(home, "Library/Keychains/login.keychain-db")
		// The native CLI needs HOME and USER to select the login keychain.
		// Only Apple's platform helper gets the database read rule.
		childHome = home
		policy += `(allow file-read* (require-all (process-attribute is-platform-binary) (literal (param "LOGIN"))))
(allow process-exec (literal "/usr/bin/security"))
(allow mach-lookup (global-name "com.apple.securityd.xpc"))`
		env = append(env, "USER="+os.Getenv("USER"), "CLAUDE_CODE_TMPDIR="+scratch, "CLAUDE_CODE_EXECUTABLE="+bin, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
	case "agy-acp":
		// agy starts an embedded language server on an ephemeral loopback port.
		policy += `(allow network-bind network-inbound (local tcp "localhost:*"))`
		const token = ".gemini/antigravity-cli/antigravity-oauth-token"
		login = filepath.Join(home, token)
		link = filepath.Join(scratch, token)
		args = []string{bin, "acp", "--include-default-customizations=false", "--disable-telemetry"}
	default:
		return nil, fmt.Errorf("unknown review provider")
	}
	if link != "" {
		policy += `(allow file-read* (literal (param "LOGIN")))`
		if err := os.MkdirAll(filepath.Dir(link), 0700); err != nil {
			return nil, err
		}
		if err := os.Symlink(login, link); err != nil {
			return nil, err
		}
	}
	params := []string{"-D", "WORK=" + work, "-D", "SCRATCH=" + scratch, "-D", "ADAPTERS=" + adapters, "-D", "NODE=" + node, "-D", "BINARY=" + bin, "-D", "LOGIN=" + login, "-p", policy}
	cmd := exec.CommandContext(ctx, "/usr/bin/sandbox-exec", append(params, args...)...)
	cmd.Dir = work
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = append(env, "HOME="+childHome)
	// The adapter spawns a CLI that can outlive its stdio parent and race
	// scratch cleanup. Cancel the entire review process group together.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd, nil
}
