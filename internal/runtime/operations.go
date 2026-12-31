package runtime

import (
	"context"
	"fmt"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
)

// Only the worker gets executable bindings. Contracts stay out of activity
// payloads. The operation key survives history and selects the same binding.
type Operation func(*Store, context.Context, string, ir.Call) (ir.Result, error)

// Operations binds exact contract versions to worker implementations. Assemble before starting the worker.
type Operations struct {
	contracts ir.Registry
	handlers  map[string]Operation
}

func (ops *Operations) Register(name string, c ir.Contract, fn Operation) error {
	if fn == nil {
		return fmt.Errorf("%s: missing implementation", name)
	}
	key, err := ops.contracts.Register(name, c)
	if err != nil {
		return err
	}
	if ops.handlers == nil {
		ops.handlers = map[string]Operation{}
	}
	ops.handlers[key] = fn
	return nil
}

func (ops Operations) Compile(raw []byte) (*ir.Program, error) {
	return ir.Compile(raw, ops.contracts)
}

func (ops Operations) Invoke(s *Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
	if c.Kind == "script" {
		out, err := script(engine.Node{ID: c.ID, Returns: c.Returns, Code: c.Code}, c.Input)
		return ir.Result{Value: out}, err
	}
	fn := ops.handlers[c.Activity]
	if fn == nil {
		return ir.Result{}, fmt.Errorf("unregistered operation %q", c.Activity)
	}
	return fn(s, ctx, id, c)
}

var builtins = func() Operations {
	var ops Operations
	bind := func(family map[string]ir.Contract, fn Operation) {
		for name, c := range family {
			if err := ops.Register(name, c, fn); err != nil {
				panic(err)
			}
		}
	}
	bind(question.Contracts(), func(s *Store, ctx context.Context, id string, c ir.Call) (ir.Result, error) {
		return question.Execute(ctx, s.DB, id, c)
	})
	bind(review.Contracts(), (*Store).invokeReview)
	return ops
}()

func (s *Store) invokeReview(ctx context.Context, id string, c ir.Call) (ir.Result, error) {
	result, err := review.Execute(ctx, s.DB, id, c, s.judge(id, c), s.factory(id, c))
	if err == nil && (c.Activity == "PanelVote" || c.Activity == "ReviewPatch") {
		s.NATS.Publish("runs."+id+".events", []byte(c.ID))
	}
	return result, err
}
