package runtime

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Each row starts one visit. Only the attempt feedback may intentionally
// change. Distinguish capturing a path from capturing the referenced bytes.
func TestVisitBinding(t *testing.T) {
	for _, tc := range []struct {
		mode             string
		enabled, missing bool
		reads, stages    int
		outcome          string
		args             []string
	}{
		{"eager", false, true, 1, 0, "missing", nil},
		{"eager", false, false, 1, 1, "skipped", nil},
		{"split", false, true, 0, 0, "skipped", nil},
		{"split", false, false, 0, 0, "skipped", nil},
		{"split", true, true, 1, 0, "missing", nil},
		{"eager", true, false, 1, 1, "stale feedback", []string{"A/one/initial", "A/one/initial"}},
		{"rebind", true, false, 2, 2, "changed visit", []string{"A/one/initial", "B/two/fix"}},
		{"path", true, false, 2, 2, "changed bytes", []string{"A/one/initial", "A/two/fix"}},
		{"split", true, false, 1, 1, "accepted", []string{"A/one/initial", "A/one/fix"}},
	} {
		t.Run(tc.mode+"/"+tc.outcome, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "source")
			write := func(path, data string) {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if !tc.missing {
				write(src, "one")
			}
			upstream := "A"
			visit := upstream
			feedback := "initial"
			boundFeedback := feedback
			var staged, args []string
			reads := 0
			stage := func() bool {
				reads++
				b, err := os.ReadFile(src)
				if os.IsNotExist(err) {
					return false
				}
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(dir, feedback)
				write(path, string(b))
				staged = append(staged, path)
				return true
			}
			execute := func() string {
				if tc.mode == "eager" && !stage() {
					return "missing"
				}
				if !tc.enabled {
					return "skipped"
				}
				for attempt := 0; attempt < 2; attempt++ {
					if tc.mode == "rebind" {
						visit = upstream
					}
					if len(staged) == 0 || tc.mode == "path" || tc.mode == "rebind" {
						if !stage() {
							return "missing"
						}
					}
					b, err := os.ReadFile(staged[len(staged)-1])
					if err != nil {
						t.Fatal(err)
					}
					if tc.mode != "eager" {
						boundFeedback = feedback
					}
					args = append(args, visit+"/"+string(b)+"/"+boundFeedback)
					if attempt == 0 {
						feedback = "fix"
						upstream = "B"
						write(src, "two")
					}
				}
				switch args[1] {
				case "A/one/fix":
					return "accepted"
				case args[0]:
					return "stale feedback"
				case "A/two/fix":
					return "changed bytes"
				default:
					return "changed visit"
				}
			}
			got := execute()
			if got != tc.outcome || reads != tc.reads || len(staged) != tc.stages || !slices.Equal(tc.args, args) {
				t.Fatal(got, reads, staged, args)
			}
			t.Logf("visits=1 enabled=%v missing=%v reads=%d staged=%d attempts=%d args=%v", tc.enabled, tc.missing, reads, len(staged), len(args), args)
		})
	}
}
