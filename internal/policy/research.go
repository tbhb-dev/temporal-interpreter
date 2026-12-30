// Package policy defines the concrete request used by v1 policy activities.
package policy

import cedar "github.com/cedar-policy/cedar-go"

func Research(ps *cedar.PolicySet, repo string) (cedar.Decision, cedar.Diagnostic) {
	return ps.IsAuthorized(cedar.EntityMap{}, cedar.Request{
		Principal: cedar.NewEntityUID("Workflow", "local"),
		Action:    cedar.NewEntityUID("Action", "research"),
		Resource:  cedar.NewEntityUID("Repository", cedar.String(repo)),
	})
}
