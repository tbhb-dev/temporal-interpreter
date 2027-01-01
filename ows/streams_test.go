package ows

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/itchyny/gojq"
)

func TestStreamOracle(t *testing.T) {
	for _, c := range []struct{ src, want string }{
		{"empty", "null"}, {"null", "null"},
		{`true, error("late")`, "fault"}, {"true, false", "[true,false]"},
	} {
		v, f := jq(c.src, nil, nil)
		if c.want == "fault" {
			if f["type"] != errorsURL+"expression" || f["status"] != 400 || v != nil {
				t.Fatalf("late error lost: %v %v", v, f)
			}
		} else if f != nil || encoded(v) != c.want {
			t.Fatal(c.src, v, f)
		}
	}
}

// Compare the emitted streams *before* Open Workflow normalization.
// Only these fixed, finite expressions reach the reference executable.
func TestReference(t *testing.T) {
	if os.Getenv("OWS_REFERENCE") != "1" {
		t.Skip("opt in to local jq 1.8.2")
	}
	if v, err := exec.Command("jq", "--version").Output(); err != nil || strings.TrimSpace(string(v)) != "jq-1.8.2" {
		t.Fatal(string(v), err)
	}
	for _, c := range []struct {
		src, goStream, refStream string
		goFail, refFail          bool
	}{
		{"empty", "", "", false, false}, {"null", "null", "null", false, false}, {"true,false", "true false", "true false", false, false},
		{`true,error("late")`, "true", "true", true, true},
		{predicate, "true", "true", false, false},
		{"9007199254740993 + 1", "9007199254740994", "9007199254740992", false, false},
		{"keys_unsorted", "", `["state","enabled"]`, true, false},
	} {
		q, err := gojq.Parse(c.src)
		if err != nil {
			t.Fatal(err)
		}
		it := q.Run(object{"state": "ok", "enabled": true})
		var stream []string
		failed := false
		for v, ok := it.Next(); ok; v, ok = it.Next() {
			if e, bad := v.(error); bad {
				if c.src == "keys_unsorted" && !strings.Contains(e.Error(), "function not defined: keys_unsorted") {
					t.Fatal(e)
				}
				failed = true
				break
			}
			stream = append(stream, encoded(v))
		}
		cmd := exec.Command("jq", "-c", "-L", t.TempDir(), c.src)
		cmd.Stdin = strings.NewReader(`{"state":"ok","enabled":true}`)
		out, err := cmd.Output()
		g, r := strings.Join(stream, " "), strings.ReplaceAll(strings.TrimSpace(string(out)), "\n", " ")
		t.Logf("%s go=%q ref=%q errors=%v/%v", c.src, g, r, failed, err)
		if g != c.goStream || r != c.refStream || failed != c.goFail || (err != nil) != c.refFail {
			t.Errorf("unexpected differential for %s", c.src)
		}
	}
}

func TestBudgets(t *testing.T) {
	// tick is an instrumented fixture operation, not a VM instruction meter.
	for _, c := range []struct {
		src, stop    string
		ticks, emits int
	}{
		{"range(10) | tick | empty", "work", 5, 0},
		{"range(10) | tick", "count", 4, 4},
		{"[range(4) | tick]", "bytes", 4, 1},
		{"[range(10) | tick]", "work", 5, 0},
		{"range(3) | tick", "done", 3, 3},
	} {
		ticks, emits, size := 0, 0, 0
		q, err := gojq.Parse(c.src)
		if err != nil {
			t.Fatal(err)
		}
		budget := errors.New("work")
		code, err := gojq.Compile(q, gojq.WithFunction("tick", 0, 0, func(v any, _ []any) any {
			ticks++
			if ticks > 4 {
				return budget
			}
			return v
		}))
		if err != nil {
			t.Fatal(err)
		}
		it := code.Run(nil)
		stop := "done"
		for v, ok := it.Next(); ok; v, ok = it.Next() {
			if e, bad := v.(error); bad {
				if !errors.Is(e, budget) {
					t.Fatal(e)
				}
				stop = "work"
				break
			}
			emits++
			size += len(encoded(v))
			if emits > 3 {
				stop = "count"
				break
			}
			if size > 8 {
				stop = "bytes"
				break
			}
		}
		if stop != c.stop || ticks != c.ticks || emits != c.emits {
			t.Fatal(c.src, stop, ticks, emits)
		}
	}
}

func TestWallClock(t *testing.T) {
	q, err := gojq.Parse("range(1000000) | empty")
	if err != nil {
		t.Fatal(err)
	}
	code, err := gojq.Compile(q)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	v, ok := code.RunWithContext(ctx, nil).Next()
	t.Logf("deadline 1ms elapsed %s returned %v", time.Since(start), v)
	e, _ := v.(error)
	if ok && !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(v)
	}
	if !ok {
		t.Log("finite work finished before cancellation")
	}
}
