package runtime

import (
	"context"
	"encoding/json"
	"fmt"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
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
		decision, _ := ps.IsAuthorized(cedar.EntityMap{}, cedar.Request{
			Principal: cedar.NewEntityUID("Workflow", "local"), Action: cedar.NewEntityUID("Action", "research"), Resource: cedar.NewEntityUID("Repository", cedar.String(repo)),
		})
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

func script(n engine.Node, v engine.Value) (engine.Value, error) {
	thread := &starlark.Thread{Name: n.ID, Print: func(*starlark.Thread, string) {}}
	thread.SetMaxExecutionSteps(50000)
	globals, err := starlark.ExecFile(thread, n.ID, n.Code, nil)
	if err != nil {
		return v, err
	}
	run, ok := globals["run"].(starlark.Callable)
	if !ok {
		return v, fmt.Errorf("script must define run(tag, data)")
	}
	data, err := json.Marshal(v.Data)
	if err != nil {
		return v, err
	}
	input, err := starlark.Call(thread, starjson.Module.Members["decode"], starlark.Tuple{starlark.String(data)}, nil)
	if err != nil {
		return v, err
	}
	result, err := starlark.Call(thread, run, starlark.Tuple{starlark.String(v.Tag), input}, nil)
	if err != nil {
		return v, err
	}
	encoded, err := starlark.Call(thread, starjson.Module.Members["encode"], starlark.Tuple{result}, nil)
	if err != nil {
		return v, err
	}
	out := engine.Value{Tag: n.Returns}
	err = json.Unmarshal([]byte(encoded.(starlark.String)), &out.Data)
	return out, err
}
