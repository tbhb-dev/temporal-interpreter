package verify

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/x/exp/ast"
)

// The research request fixes principal, action and an empty entity store.
// For unconditional rules with wildcard or equality resource scopes, every
// unnamed Repository has the same truth vector. Represent that class once.
func widerResearch(candidate, baseline *cedar.PolicySet) (string, bool, error) {
	names := map[string]bool{}
	for _, ps := range []*cedar.PolicySet{candidate, baseline} {
		if ps == nil {
			return "", false, fmt.Errorf("missing policy")
		}
		for _, p := range ps.All() {
			rule := (*ast.Policy)(p.AST())
			if len(rule.Conditions) != 0 {
				return "", false, fmt.Errorf("unsupported condition")
			}
			switch resource := rule.Resource.(type) {
			case ast.ScopeTypeAll:
			case ast.ScopeTypeEq:
				names[string(resource.Entity.ID)] = true
			default:
				return "", false, fmt.Errorf("unsupported resource scope")
			}
		}
	}
	other := "other/repo"
	for names[other] {
		other += "x"
	}
	names[other] = true
	for _, repo := range slices.Sorted(maps.Keys(names)) {
		got, err := decision(candidate, repo)
		if err != nil {
			return "", false, err
		}
		trusted, err := decision(baseline, repo)
		if err != nil {
			return "", false, err
		}
		if got == "allow" && trusted == "deny" {
			return repo, true, nil
		}
	}
	return "", false, nil
}

func TestResearchImplication(t *testing.T) {
	const trusted = `permit(principal == Workflow::"local", action == Action::"research", resource == Repository::"tbhb-dev/temporal-interpreter-test");`
	baseline, err := cedar.NewPolicySetFromBytes("host", []byte(trusted))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, source, witness     string
		examplesPass, unsupported bool
	}{
		{"original", "", "", true, false},
		{"deny-all", `forbid(principal, action, resource);`, "", false, false},
		{"extra", trusted + `permit(principal, action, resource == Repository::"extra/repo");`, "extra/repo", true, false},
		{"forbid-wins", trusted + `permit(principal, action, resource == Repository::"extra/repo"); forbid(principal, action, resource == Repository::"extra/repo");`, "", true, false},
		{"except-examples", `permit(principal, action, resource); forbid(principal, action, resource == Repository::"outside/repo"); forbid(principal, action, resource == Repository::"other/repo");`, "other/repox", true, false},
		{"other-caller", trusted + `permit(principal == Workflow::"different", action, resource);`, "", true, false},
		{"conditional", trusted + `permit(principal, action, resource) when { resource == Repository::"extra/repo" };`, "", true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := fixture(t, "research")
			if test.source != "" {
				for i, n := range r.Definition.Nodes {
					if n.ID == "authorize" {
						r.Definition.Nodes[i].Code = test.source
					}
				}
			}
			sets, err := policies(r.Definition)
			if err != nil {
				t.Fatal(err)
			}
			examples := checkCases(sets, r.Scenario.PolicyCases)
			if (examples == nil) != test.examplesPass {
				t.Fatal("example results", examples)
			}
			repo, wider, err := widerResearch(sets["authorize"], baseline)
			if (err != nil) != test.unsupported || wider != (test.witness != "") || repo != test.witness {
				t.Fatal(repo, wider, err)
			}
			t.Logf("examplesPass=%t wider=%t witness=%q error=%v", examples == nil, wider, repo, err)
		})
	}
	if _, _, err := widerResearch(nil, baseline); err == nil {
		t.Fatal("missing candidate treated as safe")
	}
}

// A repository mentioned only by the host may be the only counterexample.
func TestResearchBaselineException(t *testing.T) {
	const all = `permit(principal, action, resource);`
	candidate, err := cedar.NewPolicySetFromBytes("graph", []byte(all))
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := cedar.NewPolicySetFromBytes("host", []byte(all+`forbid(principal, action, resource == Repository::"host/exception");`))
	if err != nil {
		t.Fatal(err)
	}
	repo, wider, err := widerResearch(candidate, baseline)
	if err != nil || !wider || repo != "host/exception" {
		t.Fatal(repo, wider, err)
	}
}
