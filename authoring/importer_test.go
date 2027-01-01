package authoring

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	jsonnet "github.com/google/go-jsonnet"
)

// Split the local function out of the two-wait fixture. One entry file,
// one import and a second evaluation after a change on disk.
func TestJsonnetImporter(t *testing.T) {
	fn, body, ok := strings.Cut(read(t, "waits.jsonnet"), ";\n")
	if !ok {
		t.Fatal("missing local function")
	}
	policy := strings.Replace(fn, "local wait(minutes=30) = ", "function(minutes=30) ", 1)
	const main = `local wait = import "policy.libsonnet";`
	for _, change := range []string{"edit", "create"} {
		t.Run(change, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "policy.libsonnet")
			entry := filepath.Join(dir, "waits.jsonnet")
			control := read(t, "waits.json")
			if err := os.WriteFile(entry, []byte(main+body), 0600); err != nil {
				t.Fatal(err)
			}
			t.Chdir(t.TempDir())
			save := func(text string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			evaluate := func(vm *jsonnet.VM, want string) {
				t.Helper()
				raw, err := vm.EvaluateFile(entry)
				if want == "missing" {
					if err == nil || !strings.Contains(err.Error(), "policy.libsonnet") {
						t.Fatal(err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				expected := strings.ReplaceAll(control, `"expired": "escalate"`, `"expired": "`+want+`"`)
				if !reflect.DeepEqual(exactTree(t, []byte(raw)), exactTree(t, []byte(expected))) {
					t.Fatal(want, raw)
				}
			}
			vm := jsonnet.MakeVM()
			old := &jsonnet.FileImporter{}
			vm.Importer(old)
			prior := "missing"
			if change == "edit" {
				save(policy)
				prior = "escalate"
			}
			evaluate(vm, prior)
			save(strings.Replace(policy, "'escalate'", "'escalte'", 1))
			evaluate(vm, prior)
			vm.Importer(old)
			evaluate(vm, prior)
			fresh := jsonnet.MakeVM()
			fresh.Importer(old)
			evaluate(fresh, prior)
			vm.Importer(&jsonnet.FileImporter{})
			evaluate(vm, "escalte")
			evaluate(jsonnet.MakeVM(), "escalte")
			_, err := jsonnet.MakeVM().EvaluateAnonymousSnippet(entry, main+body)
			if err == nil || !strings.Contains(err.Error(), "waits.jsonnet:1:14-39") || !strings.Contains(err.Error(), "couldn't open import") {
				t.Fatal(err)
			}
			t.Logf("prior=%s reused importer=%s fresh importer=escalte", prior, prior)
		})
	}
}
