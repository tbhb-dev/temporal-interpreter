package ir

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Both waits produce Decision. A rename should preserve which wait
// supplies the downstream value, even when the two events are equal.
func TestWaitRename(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, ref string
		step                     int
	}{
		{"original", "review", "retry", "review", 1},
		{"dangling", "_retry", "retry", "review", 0},
		{"renamed", "_retry", "retry", "_retry", 1},
		{"reused", "_retry", "review", "review", 2},
		{"updated", "_retry", "review", "_retry", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := "nodes." + tc.ref + ".output"
			raw := fmt.Sprintf(`{"version":2,"name":"Wait origins","input":"Decision","entry":{"to":%[1]q},"budget":4,"types":{"Decision":{"record":{"event":"string"}}},"nodes":[
 {"id":%[1]q,"kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":30,"routes":[{"to":%[2]q}]},
 {"id":%[2]q,"kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":5,"routes":[{"to":"read"}]},
 {"id":"read","kind":"branch","input":"Decision","routes":[{"to":"done","send":{"ref":%[3]q}}]},
 {"id":"done","kind":"end","input":"Decision"}]}`, tc.first, tc.second, ref)
			p, err := Compile([]byte(raw), Registry{})
			if tc.step == 0 {
				if err == nil || !strings.Contains(err.Error(), "unknown producer review") {
					t.Fatal(err)
				}
				t.Log(err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			fields, err := p.BindingOptions("read", 0)
			if err != nil || !slices.Contains(fields[""].Choices, ref) {
				t.Fatal(fields, err)
			}
			for _, second := range []string{"answered", "timeout"} {
				s, err := p.Start(Value{Tag: "Decision", Data: map[string]any{"event": "start"}}, "fixture", 0)
				if err != nil {
					t.Fatal(err)
				}
				source := 0
				for !s.Done() {
					c, err := p.Current(s)
					if err != nil {
						t.Fatal(err)
					}
					var out Value
					if c.Kind == "select" {
						out, err = p.Selection(c, []string{"answered", second}[c.Step-1])
						if err != nil {
							t.Fatal(err)
						}
					}
					if c.ID == "done" {
						want := "answered"
						if tc.step == 2 {
							want = second
						}
						t.Logf("second=%s ref=%s source=%d result=%v", second, ref, source, c.Input.Data["event"])
						if source != tc.step || c.Input.Data["event"] != want {
							t.Fatal(c.Input, source)
						}
					}
					tr, err := p.Complete(s, c.Token, out, false)
					if err != nil {
						t.Fatal(err)
					}
					if c.ID == "read" {
						source = tr.Sources[ref]
					}
				}
			}
		})
	}
}
