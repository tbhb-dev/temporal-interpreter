package runtime

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Each invocation is a fresh process in the fixture's working directory.
// The supervisor supplies either a pinned source or the retained artifact.
func TestCollectionWorker(t *testing.T) {
	if os.Getenv("COLLECTION_CHILD") != "1" {
		t.Skip("collection subprocess")
	}
	if os.Getenv("COLLECTION_BUILD") == "1" {
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "tool", "compile", "-trimpath", dir+"=>pinned", "-o", "report.o", "stage/report.go")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(b))
		}
	}
	if digest := os.Getenv("COLLECTION_CHECK"); digest != "" {
		resp, err := http.Get(os.Getenv("COLLECTION_URL"))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode == 200 && string(data) == digest {
			return
		}
		if _, err := os.Stat("report.o"); os.IsNotExist(err) {
			os.Exit(72)
		}
	}
	body, err := os.ReadFile("report.o")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(os.Getenv("COLLECTION_URL"), "application/octet-stream", bytes.NewReader(body))
	if err != nil {
		if os.Getenv("COLLECTION_LOSS") == "1" {
			os.Exit(71)
		}
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
}

func TestCollectionRetry(t *testing.T) {
	if os.Getenv("DURABILITY_INTEGRATION") != "1" {
		t.Skip("runs compiler and disposable workers")
	}
	for _, tc := range []struct {
		name                         string
		budget                       int // combined build and upload attempts, or zero for split recovery
		retained, committed, visible bool
		builds, deliveries, commits  int
		outcome                      string
	}{
		{"combined-last", 1, true, true, false, 1, 1, 1, "unknown"},
		{"combined-retained", 2, true, true, false, 2, 2, 1, "confirmed"},
		{"combined-gone", 2, false, true, false, 2, 2, 1, "confirmed"},
		{"split-retained", 0, true, true, false, 1, 2, 1, "confirmed"},
		{"split-before", 0, true, false, false, 1, 2, 1, "confirmed"},
		{"split-gone", 0, false, true, false, 1, 1, 1, "unknown"},
		{"split-gone-before", 0, false, false, false, 1, 1, 0, "unknown"},
		{"split-receipt", 0, false, true, true, 1, 1, 1, "confirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			root := t.TempDir()
			source := filepath.Join(root, "report.go")
			if err := os.WriteFile(source, []byte("package report\nconst Value=1\n"), 0600); err != nil {
				t.Fatal(err)
			}
			pinned, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var first, stored []byte
			deliveries, commits := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == "GET" {
					if tc.visible && stored != nil {
						fmt.Fprintf(w, "%x", sha256.Sum256(stored))
					} else {
						w.WriteHeader(404)
					}
					return
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || len(body) == 0 {
					t.Error("empty upload", err)
					w.WriteHeader(400)
					return
				}
				deliveries++
				if deliveries == 1 {
					first = body
				}
				if !bytes.Equal(body, first) {
					t.Error("artifact changed")
					w.WriteHeader(409)
					return
				}
				if stored == nil && (deliveries > 1 || tc.committed) {
					stored = body
					commits++
				}
				if deliveries == 1 {
					panic(http.ErrAbortHandler)
				}
			}))
			defer srv.Close()
			builds, workers := 0, 0
			var digest string
			status := "unknown"
			launch := func(build bool, artifact []byte) []byte {
				t.Helper()
				dir := t.TempDir()
				workers++
				cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCollectionWorker$")
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "COLLECTION_CHILD=1", "COLLECTION_URL="+srv.URL, "GORACE=atexit_sleep_ms=0")
				if build {
					builds++
					cmd.Env = append(cmd.Env, "COLLECTION_BUILD=1")
					if err := os.Mkdir(filepath.Join(dir, "stage"), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "stage/report.go"), pinned, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					cmd.Env = append(cmd.Env, "COLLECTION_CHECK="+digest)
					if artifact != nil {
						if err := os.WriteFile(filepath.Join(dir, "report.o"), artifact, 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
				if workers == 1 {
					cmd.Env = append(cmd.Env, "COLLECTION_LOSS=1")
				}
				out, err := cmd.CombinedOutput()
				if workers > 1 {
					if err == nil {
						status = "confirmed"
					} else if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 72 {
						t.Fatal(err, string(out))
					}
					return nil
				}
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 71 {
					t.Fatal(err, string(out))
				}
				b, err := os.ReadFile(filepath.Join(dir, "report.o"))
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			artifact := launch(true, nil)
			digest = fmt.Sprintf("%x", sha256.Sum256(artifact))
			if !tc.retained {
				artifact = nil
			}
			if err := os.WriteFile(source, []byte("package report\nconst Value=2\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.budget == 2 {
				launch(true, nil)
			} else if tc.budget == 0 {
				launch(false, artifact)
			}
			mu.Lock()
			defer mu.Unlock()
			t.Logf("visits=1 attempts=%d workers=%d builds=%d deliveries=%d commits=%d outcome=%s elapsed=%v", builds, workers, builds, deliveries, commits, status, time.Since(start))
			if builds != tc.builds || deliveries != tc.deliveries || commits != tc.commits || status != tc.outcome {
				t.Fatal("unexpected effects")
			}
		})
	}
}
