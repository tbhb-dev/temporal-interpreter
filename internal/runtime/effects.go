package runtime

import (
	"context"
	"fmt"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/policy"
	"go.temporal.io/sdk/temporal"
)

func (s *Store) Execute(ctx context.Context, t Task) (engine.Value, error) {
	v := t.Call.Input
	switch t.Node.Kind {
	case "script":
		return script(t.Node, v)
	case "policy":
		ps, err := cedar.NewPolicySetFromBytes(t.Node.ID, []byte(t.Node.Code))
		if err != nil {
			return v, err
		}
		repo, _ := v.Data["repo"].(string)
		decision, _ := policy.Research(ps, repo)
		if decision != cedar.Allow {
			return v, temporal.NewNonRetryableApplicationError("research denied", "PolicyDenied", nil)
		}
	case "agent":
		summary, err := s.research(ctx, t)
		if err != nil {
			return v, err
		}
		v.Data["research"] = summary
	default:
		return v, fmt.Errorf("unsupported activity %q", t.Node.Kind)
	}
	return v, nil
}

func script(n engine.Node, v engine.Value) (engine.Value, error) { return engine.Script(n, v) }
