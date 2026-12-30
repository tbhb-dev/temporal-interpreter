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
