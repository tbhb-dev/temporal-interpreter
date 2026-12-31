package hierarchy

import (
	"context"
	"fmt"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// Fault targets an exact stable partition in one offline invocation.
// "primary" leaves the separately pinned recovery child available.
type Fault struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// Simulate uses canonical depth-first order. It models data, failure
// propagation and cancellation, not every possible worker interleaving.
func Simulate(ctx context.Context, j Job, fault *Fault) (ir.Value, []Record, string, error) {
	var records []Record
	hit := false
	if fault != nil && fault.Kind != "fail" && fault.Kind != "primary" && fault.Kind != "cancel" {
		return ir.Value{}, nil, "", fmt.Errorf("invalid partition fault")
	}
	var walk func(Job) (Result, error)
	walk = func(x Job) (result Result, err error) {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		r := x.Record()
		index := len(records)
		records = append(records, r)
		defer func() { records[index] = r }()
		targeted := fault != nil && fault.Path == x.Path
		if targeted {
			hit = true
			if fault.Kind == "cancel" {
				r.Status = "canceled"
				return result, context.Canceled
			}
		}
		var parts []Result
		for _, child := range x.Split() {
			part, e := walk(child)
			if e != nil {
				r.Status = "canceled"
				return result, e
			}
			if part.Error != "" {
				return x.Finish(&r, part), nil
			}
			parts = append(parts, part)
		}
		sub, input, out := x.Prepare(parts)
		for {
			var a Attempt
			if targeted && (len(r.Attempts) == 0 || fault.Kind == "fail") {
				a = Attempt{Revision: sub.Revision, Error: "injected failure"}
			} else {
				a, err = Eval(ctx, sub, input)
				if err != nil {
					return result, err
				}
			}
			r.Attempts = append(r.Attempts, a)
			if !x.NeedsRecovery(r) {
				break
			}
			sub = x.Spec.Recovery
		}
		return x.Finish(&r, out), nil
	}
	out, err := walk(j)
	if err == context.Canceled && ctx.Err() == nil {
		return ir.Value{}, records, "canceled", nil
	}
	if err != nil {
		return ir.Value{}, nil, "", err
	}
	if fault != nil && !hit {
		return ir.Value{}, nil, "", fmt.Errorf("partition %q not reached", fault.Path)
	}
	if out.Error != "" {
		return ir.Value{}, records, out.Error, nil
	}
	v, err := j.Output(out)
	return v, records, "", err
}
