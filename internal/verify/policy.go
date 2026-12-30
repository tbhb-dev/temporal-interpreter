package verify

import (
	"fmt"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/cedar-policy/cedar-go/x/exp/ast"
	"github.com/cedar-policy/cedar-go/x/exp/schema"
	"github.com/cedar-policy/cedar-go/x/exp/schema/validate"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/policy"
)

const researchSchema = `
entity Workflow;
entity Repository;
action research appliesTo {principal: Workflow, resource: Repository, context: {}};
`

type PolicyCase struct {
	Node string `json:"node"`
	Repo string `json:"repo"`
	Want string `json:"want"`
}

// Strict validation is an offline check. Replaying old workflow histories
// must not depend on the current schema or validator version.
func policies(d engine.Definition) (map[string]*cedar.PolicySet, error) {
	var sc schema.Schema
	if err := sc.UnmarshalCedar([]byte(researchSchema)); err != nil {
		return nil, err
	}
	rs, err := sc.Resolve()
	if err != nil {
		return nil, err
	}
	v := validate.New(rs, validate.WithStrict())
	sets := map[string]*cedar.PolicySet{}
	for _, n := range d.Nodes {
		if n.Kind != "policy" {
			continue
		}
		ps, err := cedar.NewPolicySetFromBytes(n.ID, []byte(n.Code))
		if err != nil {
			return nil, err
		}
		for id, p := range ps.All() {
			if err := v.Policy(string(id), (*ast.Policy)(p.AST())); err != nil {
				return nil, fmt.Errorf("%s Cedar schema: %w", n.ID, err)
			}
		}
		sets[n.ID] = ps
	}
	return sets, nil
}
func checkCases(sets map[string]*cedar.PolicySet, cases []PolicyCase) error {
	for _, c := range cases {
		ps := sets[c.Node]
		if ps == nil || (c.Want != "allow" && c.Want != "deny") {
			return fmt.Errorf("invalid policy case for %q", c.Node)
		}
		got, err := decision(ps, c.Repo)
		if err != nil {
			return err
		}
		if got != c.Want {
			return fmt.Errorf("%s research on %q: got %s, want %s", c.Node, c.Repo, got, c.Want)
		}
	}
	return nil
}

func decision(ps *cedar.PolicySet, repo string) (string, error) {
	d, diag := policy.Research(ps, repo)
	if len(diag.Errors) > 0 {
		return "", fmt.Errorf("Cedar: %s", diag.Errors[0].Message)
	}
	if d == cedar.Allow {
		return "allow", nil
	}
	return "deny", nil
}
