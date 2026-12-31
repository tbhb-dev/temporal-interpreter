package runtime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

func TestIssueRetryBudget(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status []int
		ok     bool
	}{
		{"recovery", []int{502, 503, 200}, true},
		{"exhausted", []int{503, 503, 503}, false},
		{"forbidden", []int{403}, false},
		{"rate limited", []int{429}, false},
		{"malformed", []int{200}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := int(calls.Add(1)) - 1
				if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer test" {
					t.Error("wrong request")
				}
				w.WriteHeader(tc.status[min(i, len(tc.status)-1)])
				if tc.ok {
					fmt.Fprint(w, `{"number":1,"title":"Test","body":"Acceptance","state":"open"}`)
				}
			}))
			defer srv.Close()
			ev, err := fetchIssue(t.Context(), srv.Client(), srv.URL, "test")
			if (err == nil) != tc.ok || ev.Attempts != len(tc.status) || int(calls.Load()) != ev.Attempts || tc.ok && ev.Title != "Test" {
				t.Fatal(ev, err, calls.Load())
			}
		})
	}
}

func TestIssueCancelStopsBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		w.WriteHeader(503)
	}))
	defer srv.Close()
	ev, err := fetchIssue(ctx, srv.Client(), srv.URL, "test")
	if err == nil || ev.Attempts != 1 {
		t.Fatal(ev, err)
	}
}

func newFactoryRepo(t *testing.T) func(...string) string {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS sandbox-exec")
	}
	repo := t.TempDir()
	t.Setenv("TEST_REPO", repo)
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", repo, "-c", "core.hooksPath=/dev/null", "-c", "user.name=Fixture", "-c", "user.email=fixture@example.org"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		return string(out)
	}
	git("init", "-q")
	git("commit", "--no-gpg-sign", "--allow-empty", "-m", "base")
	return git
}

func TestFactoryWorktree(t *testing.T) {
	git := newFactoryRepo(t)
	r, err := ReviewInput(t.Context(), ir.Value{Tag: "FactoryIssue", Data: map[string]any{"number": 1}}, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	var s Store
	for _, op := range []string{"FetchIssue", "BuildPatch", "TestPatch", "FixPatch", "TestPatch"} {
		ev, err := s.factory("fixture", ir.Call{Activity: op})(t.Context(), r)
		if err != nil {
			t.Fatal(op, err)
		}
		if err = r.ApplyPatch(op, ev, nil); err != nil {
			t.Fatal(op, err)
		}
	}
	first, last := r.Factory.Rounds[0], r.Factory.Latest()
	if first.Passed || !strings.Contains(first.Tests, "AssertionError") || !last.Passed || last.Digest == first.Digest {
		t.Fatal(first.Tests, last.Tests)
	}
	last.Patch += "tamper"
	if _, _, err = runAcceptance(t.Context(), r.Head, last); err == nil {
		t.Fatal("tested a changed patch")
	}
	if git("status", "--porcelain") != "" || strings.Count(git("worktree", "list", "--porcelain"), "worktree ") != 1 {
		t.Fatal("worktree leaked")
	}
}
