//go:build darwin

package runtime

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
)

func TestReviewSandboxIsolation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "never-forward")
	t.Setenv("BROKER_TOKEN", "never-forward")
	for _, name := range []string{"node", "codex", "claude", "agy"} {
		if err := os.WriteFile(filepath.Join(home, name), nil, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, provider := range []string{"codex-acp", "claude-acp", "agy-acp"} {
		t.Run(provider, func(t *testing.T) {
			cmd, err := reviewSandbox(t.Context(), provider, t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if cmd.Path != "/usr/bin/sandbox-exec" || !cmd.SysProcAttr.Setpgid || strings.Contains(strings.Join(cmd.Env, "\n"), "never-forward") {
				t.Fatal("review must use an isolated process group and environment")
			}
			profile := cmd.Args[slices.Index(cmd.Args, "-p")+1]
			if strings.Contains(profile, "network-bind") != (provider == "agy-acp") {
				t.Fatal("only agy needs a listener")
			}
			claude := provider == "claude-acp"
			if strings.Contains(profile, "/usr/bin/security") != claude || slices.Contains(cmd.Env, "HOME="+home) != claude {
				t.Fatal("only Claude needs the Keychain helper and native home")
			}
			if claude && (!strings.Contains(profile, "is-platform-binary") || strings.Contains(profile, `(allow file-read* (literal (param "LOGIN")))`)) {
				t.Fatal("direct Keychain read rule must be platform-only")
			}
		})
	}
}

// Opt in locally. This uses installed adapters, native logins and the network.
// /usage is handled locally by the pinned Claude adapter. Never print its reply.
func TestNativeReviewSessions(t *testing.T) {
	mode := os.Getenv("CHECK_NATIVE_ACP")
	if mode != "1" && mode != "setup" {
		t.Skip("requires operator logins")
	}
	t.Chdir("../..")
	for _, provider := range []string{"codex-acp", "claude-acp", "agy-acp"} {
		t.Run(provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			work, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			cmd, err := reviewSandbox(ctx, provider, work, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { in.Close(); cancel(); cmd.Wait() }()
			claude := provider == "claude-acp"
			prompt := ""
			if claude && mode == "1" {
				prompt = "/usage"
			}
			id := identity.Start(provider)
			reply, err := acp(in, out, work, prompt, claude, &id, func(string) {}, func() string { return "" })
			if err != nil {
				t.Fatal(err)
			}
			if id.Session == "" || id.AdapterVersion == "" || (!claude && id.Trailer() == "") {
				t.Fatal("missing ACP session metadata")
			}
			if claude && mode == "1" && !strings.Contains(reply, "subscription usage") {
				t.Fatal("ACP session did not report a Claude subscription")
			}
		})
	}
}
