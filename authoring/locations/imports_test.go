package locations

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apple/pkl-go/pkl"
	dhall "github.com/philandstuff/dhall-golang/v6"
	"github.com/philandstuff/dhall-golang/v6/core"
	"github.com/philandstuff/dhall-golang/v6/imports"
	"github.com/philandstuff/dhall-golang/v6/parser"
	"github.com/philandstuff/dhall-golang/v6/term"
)

func writeSource(t *testing.T, path, source string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
}

// Keep the input path absolute and put another policy beside the process.
// Resolve the same local import with and without a source ancestor.
func TestDhallOrigin(t *testing.T) {
	policy, rest, ok := strings.Cut(fixture(t, "dhall"), "let defaultMinutes")
	if !ok {
		t.Fatal("missing split")
	}
	policy = strings.TrimPrefix(policy, "let wait =")
	dir, other := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "waits.dhall")
	writeSource(t, path, "let wait = ./policy.dhall\nlet defaultMinutes"+rest)
	local := filepath.Join(dir, "policy.dhall")
	writeSource(t, local, policy)
	writeSource(t, filepath.Join(other, "policy.dhall"), strings.Replace(policy, `"escalate"`, `"escalte"`, 1))
	var implicit, explicit any
	t.Run("another-working-directory", func(t *testing.T) {
		t.Chdir(other)
		if err := dhall.UnmarshalFile(path, &implicit); err != nil {
			t.Fatal(err)
		}
		tree, err := parser.ParseFile(path)
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := imports.Load(tree, term.LocalFile(path))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := core.TypeOf(loaded); err != nil {
			t.Fatal(err)
		}
		if err := dhall.Decode(core.Eval(loaded), &explicit); err != nil {
			t.Fatal(err)
		}
		writeSource(t, local, strings.Replace(policy, `"escalate"`, `{- 💡 -}`, 1))
		_, err = imports.Load(tree, term.LocalFile(path))
		if err == nil || !strings.Contains(err.Error(), local+":8:11") {
			t.Fatal(err)
		}
		t.Log(strings.Split(err.Error(), "no match")[0])
	})
	for _, item := range []struct {
		value any
		typo  bool
	}{{implicit, true}, {explicit, false}} {
		raw, err := json.Marshal(item.value)
		if err != nil {
			t.Fatal(err)
		}
		compare(t, string(raw), item.typo)
	}
}

func TestPklOrigin(t *testing.T) {
	if os.Getenv("AUTHORING_CLI") != "1" {
		t.Skip("requires pinned Pkl")
	}
	policy, rest, ok := strings.Cut(fixture(t, "pkl"), "properties {")
	if !ok {
		t.Fatal("missing split")
	}
	dir := t.TempDir()
	main := filepath.Join(dir, "waits.pkl")
	local := filepath.Join(dir, "policy.pkl")
	source := "import \"policy.pkl\"\nproperties {" + strings.ReplaceAll(rest, "new Wait", "new policy.Wait")
	writeSource(t, main, source)
	writeSource(t, local, policy)
	evaluator := func() pkl.Evaluator {
		e, err := pkl.NewEvaluator(t.Context(), func(o *pkl.EvaluatorOptions) {
			o.OutputFormat = "json"
			o.RootDir = dir
			o.AllowedModules = []string{"pkl:", "file:"}
			o.AllowedResources = []string{"^prop:pkl[.]outputFormat$"}
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { e.Close() })
		return e
	}
	expand := func(e pkl.Evaluator) string {
		raw, err := e.EvaluateOutputText(t.Context(), pkl.FileSource(main))
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	e := evaluator()
	initial := expand(e)
	compare(t, initial, false)
	writeSource(t, local, strings.Replace(policy, `"escalate"`, `/* 💡 */ "escalte"`, 1))
	again := expand(e)
	if again != initial {
		t.Fatal("same evaluator changed result", again)
	}
	copyPath := filepath.Join(dir, "another.pkl")
	writeSource(t, copyPath, source)
	second, err := e.EvaluateOutputText(t.Context(), pkl.FileSource(copyPath))
	if err != nil {
		t.Fatal(err)
	}
	if second != initial {
		t.Fatal("new entry changed imported value", second)
	}
	compare(t, expand(evaluator()), true)
	writeSource(t, local, strings.Replace(policy, `"escalate"`, `/* 💡 */ 3`, 1))
	_, err = evaluator().EvaluateOutputText(t.Context(), pkl.FileSource(main))
	if err == nil || !strings.Contains(err.Error(), "policy.pkl") || !strings.Contains(err.Error(), "3 | expired: String") {
		t.Fatal(err)
	}
	t.Log(err)
}
