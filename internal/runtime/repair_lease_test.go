package runtime

import (
	"os/exec"
	"strings"
	"testing"
)

// Exercise only the Git boundary of PushCandidate, with a private bare
// repository and synthetic commits. No forge or delivery grant is involved.
func TestRepairLease(t *testing.T) {
	source, remote := t.TempDir(), t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := gitText(t.Context(), dir, args...)
		if err != nil {
			t.Fatal(args, err)
		}
		return strings.TrimSpace(out)
	}
	git(source, "init", "-q")
	git(remote, "init", "-q", "--bare")
	tree := git(source, "write-tree")
	commit := func(name, parent string) string {
		args := []string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.org", "commit-tree", "--no-gpg-sign", tree, "-m", name}
		if parent != "" {
			args = append(args, "-p", parent)
		}
		return git(source, args...)
	}
	a := commit("observed", "")
	b := commit("competing writer", a)
	c := commit("approved candidate", a)
	if git(source, "rev-parse", c+"^") != a {
		t.Fatal("candidate parent")
	}
	// Seed both objects in the temporary destination without updating the tested ref.
	git(source, "push", "-q", remote, b+":refs/heads/agent/seed-b", c+":refs/heads/agent/seed-c")
	for _, tc := range []struct {
		name        string
		moves       []string
		flag, final string
	}{
		{"steady", nil, " ", c},
		{"advanced", []string{b}, "!", b},
		{"returned", []string{b, a}, " ", c},
		{"deleted", []string{""}, "!", ""},
		{"recreated", []string{"", a}, " ", c},
		{"already-there", []string{c}, "=", c},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := "refs/heads/agent/" + tc.name
			git(remote, "update-ref", ref, a)
			for _, move := range tc.moves {
				if move == "" {
					git(remote, "update-ref", "-d", ref)
				} else {
					git(remote, "update-ref", ref, move)
				}
			}
			// Keep porcelain output on rejection too. gitText drops it on error.
			out, err := exec.CommandContext(t.Context(), "git", "-C", source, "push", "--porcelain", "--force-with-lease="+ref+":"+a, remote, c+":"+ref).Output()
			if (err != nil) != (tc.flag == "!") || !strings.Contains(string(out), "\n"+tc.flag+"\t") {
				t.Fatalf("push %q: %v", out, err)
			}
			tip := git(remote, "for-each-ref", "--format=%(objectname)", ref)
			if tip != tc.final {
				t.Fatal(tip)
			}
			t.Logf("moves=%d flag=%q atCandidate=%t", len(tc.moves), tc.flag, tip == c)
		})
	}

	// Model a second ref which all participating writers advance on
	// each change, even if the repair branch returns to A.
	initial := commit("observed generation", "")
	changed := commit("advanced generation", initial)
	returned := commit("restored generation", changed)
	next := commit("publish generation", initial)
	git(source, "push", "-q", remote, returned+":refs/heads/agent/seed-generation")
	for _, tc := range []struct {
		name                       string
		cycle, track, send, atomic bool
		head, generation           string
	}{
		{"paired", false, true, true, true, c, next},
		{"paired-return", true, true, true, true, a, returned},
		{"separate-return", true, true, true, false, c, returned},
		{"lease-only-return", true, true, false, true, c, returned},
		{"untracked-return", true, false, true, true, c, next},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := "refs/heads/agent/" + tc.name
			generation := ref + "-generation"
			git(remote, "update-ref", ref, a)
			git(remote, "update-ref", generation, initial)
			if tc.cycle {
				git(remote, "update-ref", ref, b)
				if tc.track {
					git(remote, "update-ref", generation, changed)
				}
				git(remote, "update-ref", ref, a)
				if tc.track {
					git(remote, "update-ref", generation, returned)
				}
			}
			args := []string{"push", "--force-with-lease=" + ref + ":" + a, "--force-with-lease=" + generation + ":" + initial}
			if tc.atomic {
				args = append(args, "--atomic")
			}
			args = append(args, remote, c+":"+ref)
			if tc.send {
				args = append(args, next+":"+generation)
			}
			_, err := gitText(t.Context(), source, args...)
			head := git(remote, "rev-parse", ref)
			witness := git(remote, "rev-parse", generation)
			t.Logf("failed=%t published=%t generationAdvancedByPublisher=%t", err != nil, head == c, witness == next)
			if (err != nil) != (tc.cycle && tc.track && tc.send) || head != tc.head || witness != tc.generation {
				t.Fatal(err, head, witness)
			}
		})
	}

	// Discard the first reply. Each delivery expects an absent receipt
	// ref at a stable name and tries to install it alongside C.
	stamp := commit("receipt for C attempt one", c)
	retryStamp := commit("receipt for C attempt two", c)
	for _, tc := range []struct {
		name, prior, retry        string
		before, seen, after, last string
	}{
		{"dropped", "none", stamp, a, "", c, stamp},
		{"unchanged", "applied", stamp, c, stamp, c, stamp},
		{"rewound", "rewind", stamp, a, stamp, c, stamp},
		{"rewound-new-stamp", "rewind", retryStamp, a, stamp, a, stamp},
		{"dropped-new-stamp", "none", retryStamp, a, "", c, retryStamp},
		{"forgotten", "forget", retryStamp, a, "", c, retryStamp},
		{"other-writer", "other", retryStamp, c, "", c, retryStamp},
	} {
		t.Run("receipt-"+tc.name, func(t *testing.T) {
			ref := "refs/heads/agent/work-" + tc.name
			receipt := "refs/heads/agent/receipt-" + tc.name
			git(remote, "update-ref", ref, a)
			send := func(value string) error {
				_, err := gitText(t.Context(), source, "push", "--atomic", "--force-with-lease="+ref+":"+a, "--force-with-lease="+receipt+":", remote, c+":"+ref, value+":"+receipt)
				return err
			}
			switch tc.prior {
			case "other":
				git(remote, "update-ref", ref, c, a)
			case "applied", "rewind", "forget":
				if err := send(stamp); err != nil {
					t.Fatal(err)
				}
				if tc.prior != "applied" {
					git(remote, "update-ref", ref, a, c)
				}
				if tc.prior == "forget" {
					git(remote, "update-ref", "-d", receipt, stamp)
				}
			}
			read := func() (string, string) {
				return git(remote, "rev-parse", ref), git(remote, "for-each-ref", "--format=%(objectname)", receipt)
			}
			before, seen := read()
			if before != tc.before || seen != tc.seen {
				t.Fatal(before, seen)
			}
			err := send(tc.retry)
			after, last := read()
			t.Logf("beforeC=%t receipt=%t retryFailed=%t changedHead=%t", before == c, seen != "", err != nil, after != before)
			if (err != nil) != (tc.after == a) || last != tc.last || after != tc.after {
				t.Fatal(after, last, err)
			}
		})
	}
}
