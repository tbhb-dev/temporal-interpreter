package runtime

import (
	"os"
	"strings"
	"testing"
)

// Measure retrieval separately from graph scheduling. The rubric is used
// only after retrieval and never supplies a query or ranks a result.
func TestResearchRetrieval(t *testing.T) {
	if os.Getenv("RESEARCH_INTEGRATION") != "1" {
		t.Skip("requires pinned Git objects")
	}
	const rev = "07f36a7733bfb14abdbbad7b6e5676596d979ca2"
	// Plan the runtime and README portion of changing both local ports.
	groups := map[string][]string{
		"guide":  {"README.md:19", "README.md:97", "README.md:98"},
		"cli":    {"cmd/flow/main.go:152"},
		"server": {"cmd/server/main.go:68", "cmd/server/main.go:380", "cmd/server/main.go:384"},
		"studio": {"web/vite.config.ts:8", "web/vite.config.ts:14"},
	}
	type search struct {
		pattern string
		limit   int
	}
	combined := []search{{"5173|8090", 9}}
	split := []search{{"5173", 4}, {"8090", 5}}
	uneven := []search{{"5173", 3}, {"8090", 6}}
	for _, tc := range []struct {
		name                string
		queries             []search
		excludeTests, share bool
		hits, ready         int
	}{
		{"combined", combined, false, false, 7, 3},
		{"split", split, false, false, 8, 3},
		{"combined-runtime", combined, true, false, 9, 4},
		{"split-runtime", split, true, false, 9, 4},
		{"split-underallocates-studio", uneven, true, false, 8, 3},
		{"reallocate", uneven, true, true, 9, 4},
		{"reallocate-unfiltered", uneven, false, true, 7, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := map[string]string{}
			var scanned int
			var selected, extra []string
			for _, q := range tc.queries {
				args := []string{"grep", "-n", "-E", q.pattern, rev, "--", "README.md", "cmd", "web/src", "web/vite.config.ts"}
				if tc.excludeTests {
					args = append(args, ":(exclude)*_test.go")
				}
				raw, err := gitText(t.Context(), "../..", args...)
				if err != nil {
					t.Fatal(err)
				}
				lines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
				scanned += len(lines)
				n := min(q.limit, len(lines))
				selected = append(selected, lines[:n]...)
				extra = append(extra, lines[n:]...)
			}
			if tc.share {
				selected = append(selected, extra[:min(9-len(selected), len(extra))]...)
			}
			for _, line := range selected {
				parts := strings.SplitN(line, ":", 4)
				if len(parts) != 4 || parts[0] != rev {
					t.Fatal(line)
				}
				evidence[parts[1]+":"+parts[2]] = parts[3]
			}
			hits, ready := 0, 0
			for group, refs := range groups {
				complete := true
				for _, ref := range refs {
					if evidence[ref] == "" {
						t.Log("missing", group, ref)
						complete = false
						continue
					}
					hits++
				}
				if complete {
					ready++
				}
			}
			t.Logf("searches=%d matches=%d retained=%d relevant=%d/9 complete=%d/4", len(tc.queries), scanned, len(evidence), hits, ready)
			if len(evidence) > 9 || hits != tc.hits || ready != tc.ready {
				t.Fatal("coverage changed")
			}
		})
	}
}
