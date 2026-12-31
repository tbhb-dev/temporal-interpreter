// Package hierarchy shares partitioning and result semantics between the
// Temporal scheduler and the offline interpreter. Only Eval executes scripts.
package hierarchy

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

type Job struct {
	Spec                      ir.Hierarchy
	Input                     ir.Value
	Root, Path                string
	Step, Start, Depth, Slots int
}

type Result struct {
	Value     ir.Value `json:"value"`
	Failed    []int    `json:"failed,omitempty"`
	Recovered []int    `json:"recovered,omitempty"`
	Error     string   `json:"error,omitempty"`
}

type Visit struct {
	ID        string        `json:"id"`
	Next      string        `json:"next,omitempty"`
	Decisions []ir.Decision `json:"decisions,omitempty"`
}

type Attempt struct {
	Revision string    `json:"revision"`
	Visits   []Visit   `json:"visits,omitempty"`
	Error    string    `json:"error,omitempty"`
	Output   *ir.Value `json:"output,omitempty"`
}

type Record struct {
	Path     string    `json:"path"`
	Role     string    `json:"role"`
	Step     int       `json:"step"`
	Start    int       `json:"start"`
	Count    int       `json:"count"`
	Status   string    `json:"status"`
	Revision string    `json:"revision"`
	Workflow string    `json:"workflow,omitempty"`
	Run      string    `json:"run,omitempty"`
	Attempts []Attempt `json:"attempts,omitempty"`
	Result   *Result   `json:"result,omitempty"`
}

func Plan(p *ir.Program, c ir.Call, root string) (Job, error) {
	j := Job{Spec: p.Hierarchy(c.ID), Root: root, Step: c.Step, Path: "0", Slots: 1, Input: c.Input}
	if b, err := json.Marshal(j); err != nil || len(b) > 384<<10 {
		return Job{}, fmt.Errorf("child payload exceeds 384 KiB")
	}
	t := j.Spec.Tree
	if t == nil {
		return j, nil
	}
	j.Slots = t.Concurrency
	if j.count() > 4096 {
		return Job{}, fmt.Errorf("tree exceeds 4096 records")
	}
	remaining := t.MaxChildren
	var visit func(Job) error
	visit = func(x Job) error {
		remaining--
		if remaining < 0 || x.Depth > t.MaxDepth {
			return fmt.Errorf("partition %s exceeds maxChildren or maxDepth", x.Path)
		}
		for _, sub := range x.Split() {
			if err := visit(sub); err != nil {
				return err
			}
		}
		return nil
	}
	return j, visit(j)
}

func (j Job) count() int {
	if j.Spec.Tree == nil {
		return 1
	}
	return len(j.Input.Data["items"].([]any))
}

func (j Job) Split() []Job {
	t, n := j.Spec.Tree, j.count()
	if t == nil || n == 0 || j.Depth > 0 && n <= t.LeafSize {
		return nil
	}
	k := min(t.Fanout, (n+t.LeafSize-1)/t.LeafSize)
	out := make([]Job, k)
	for i := range out {
		a, b := i*n/k, (i+1)*n/k
		x := j
		x.Start += a
		x.Path += "." + strconv.Itoa(i)
		x.Depth++
		// Siblings each inherit a fraction of the parent's capacity. When k
		// exceeds Slots the scheduler starts at most Slots siblings together.
		x.Slots = max(1, j.Slots/k)
		x.Input.Data = map[string]any{"items": j.Input.Data["items"].([]any)[a:b]}
		out[i] = x
	}
	return out
}

func (j Job) Record() Record {
	r := Record{Step: j.Step, Path: j.Path, Start: j.Start, Count: j.count(), Revision: j.Spec.Primary.Revision, Status: "running", Role: "call"}
	if t := j.Spec.Tree; t != nil {
		r.Role = "map"
		if j.Depth == 0 || r.Count > t.LeafSize {
			r.Role = "reduce"
			r.Revision = t.Reducer
		}
	}
	return r
}

func (j Job) indices() []int {
	ids := make([]int, j.count())
	for i := range ids {
		ids[i] = i + j.Start
	}
	return ids
}

// Inputs and failures follow partition order even if completions race.
// Empty batches reduce [] so the reducer defines its own identity.
func (j Job) Prepare(parts []Result) (ir.Child, ir.Value, Result) {
	if j.Spec.Tree == nil || len(parts) == 0 && j.count() > 0 {
		return j.Spec.Primary, j.Input, Result{}
	}
	values := []any{}
	out := Result{}
	for _, r := range parts {
		if r.Error != "" {
			return ir.Child{}, ir.Value{}, r
		}
		out.Failed = append(out.Failed, r.Failed...)
		out.Recovered = append(out.Recovered, r.Recovered...)
		if r.Value.Tag != "" {
			values = append(values, r.Value.Data)
		}
	}
	return j.Spec.Reducer, ir.Value{Tag: string(j.Spec.Reducer.Input), Data: map[string]any{"items": values}}, out
}

func (j Job) NeedsRecovery(r Record) bool {
	return r.Role == "map" && j.Spec.Recovery.Revision != "" && len(r.Attempts) == 1 && r.Attempts[0].Error != ""
}

func (j Job) Finish(r *Record, out Result) Result {
	if out.Error == "" {
		a := r.Attempts[len(r.Attempts)-1]
		if a.Error != "" {
			if r.Role == "map" && j.Spec.Tree.Partial {
				out.Failed = j.indices()
			} else {
				out.Error = j.Path + ": " + a.Error
			}
		} else {
			out.Value = *a.Output
			if len(r.Attempts) > 1 {
				out.Recovered = j.indices()
			}
		}
	}
	r.Status = "completed"
	switch {
	case out.Error != "":
		r.Status = "failed"
	case len(out.Failed) > 0:
		r.Status = "partial"
	case len(out.Recovered) > 0:
		r.Status = "recovered"
	}
	r.Result = &out
	return out
}

func (j Job) Output(out Result) (ir.Value, error) {
	if out.Error != "" {
		return ir.Value{}, fmt.Errorf("%s", out.Error)
	}
	if j.Spec.Tree == nil {
		return out.Value, nil
	}
	if out.Value.Tag == "" {
		return ir.Value{}, fmt.Errorf("no partition result")
	}
	return ir.Value{Tag: j.Spec.Returns, Data: map[string]any{"value": out.Value.Data, "failed": append([]int{}, out.Failed...), "recovered": append([]int{}, out.Recovered...)}}, nil
}

// Eval is an activity in live execution. The offline harness invokes the
// same restricted child interpreter without Temporal, credentials or I/O.
func Eval(ctx context.Context, child ir.Child, input ir.Value) (a Attempt, err error) {
	a.Revision = child.Revision
	p, err := ir.Compile(child.Definition, ir.Registry{})
	if err != nil {
		return a, err
	}
	s, err := p.Start(input, "child", 0)
	if err != nil {
		return a, err
	}
	for !s.Done() {
		if err := ctx.Err(); err != nil {
			return a, err
		}
		c, err := p.Current(s)
		if err != nil {
			return a, err
		}
		v := c.Input
		if !c.Exhausted && c.Kind == "script" {
			v, err = engine.Script(engine.Node{ID: c.ID, Code: c.Code, Returns: c.Returns}, v)
			if err != nil {
				a.Visits = append(a.Visits, Visit{ID: c.ID})
				a.Error = err.Error()
				if len(a.Error) > 512 {
					a.Error = a.Error[:512]
				}
				return a, nil
			}
		}
		var inspection ir.Inspection
		tr, err := p.Step(s, c.Token, v, false, &inspection)
		if err != nil {
			return a, err
		}
		a.Visits = append(a.Visits, Visit{ID: c.ID, Next: tr.Next, Decisions: inspection.Decisions})
		if s.Done() {
			if v.Tag != string(child.Output) {
				return a, fmt.Errorf("child returned %s, expected %s", v.Tag, child.Output)
			}
			data, err := json.Marshal(v)
			if err != nil || len(data) > 16<<10 {
				return a, fmt.Errorf("child result exceeds 16 KiB")
			}
			a.Output = &v
		}
	}
	return a, nil
}
