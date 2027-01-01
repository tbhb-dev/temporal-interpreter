package ows

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/itchyny/gojq"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

type request struct {
	Def               object
	Input             any
	RetryDelivery     bool
	SharedRetryWindow bool
	Resume            *checkpoint
}
type visit struct {
	Path       string
	Raw, Bound any
	Skipped    bool
	Attempts   int
}
type result struct {
	Output      any
	Fault       object
	Unsupported string
	Order       []string
	Visits      []visit
}
type machine struct {
	ctx               workflow.Context
	pending           *checkpoint
	waiting           bool
	sharedRetryWindow bool
	result
}

const errorsURL = "https://open-workflow-specification.org/spec/1.0.0/errors/"

func fault(kind string, status int, title string) object {
	return object{"type": errorsURL + kind, "status": status, "title": title}
}
func badExpr(err error) object { return fault("expression", 400, err.Error()) }

// This adapter evaluates only the pinned expressions in this package. No
// module loader, host environment, filesystem access or shell execution.
func jq(src string, dot any, vars object) (any, object) {
	q, err := gojq.Parse(src)
	if err != nil {
		return nil, badExpr(err)
	}
	var names []string
	var args []any
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		names = append(names, "$"+k)
		args = append(args, vars[k])
	}
	code, err := gojq.Compile(q, gojq.WithVariables(names))
	if err != nil {
		return nil, badExpr(err)
	}
	it := code.Run(dot, args...)
	var values []any
	for v, ok := it.Next(); ok; v, ok = it.Next() {
		if err, ok := v.(error); ok {
			return nil, badExpr(err)
		}
		values = append(values, v)
	}
	switch len(values) {
	case 0:
		return nil, nil
	case 1:
		return values[0], nil
	}
	return values, nil
}

// Strict expression slots require delimiters. Templates allow literal leaves.
// Never feed the result of an expression back through this walker.
func (m *machine) eval(spec, dot any, vars object, expr bool) (any, object) {
	switch v := spec.(type) {
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "${") && strings.HasSuffix(trimmed, "}") {
			return jq(trimmed[2:len(trimmed)-1], dot, vars)
		}
		if expr {
			return nil, fault("configuration", 400, "bare expression in strict mode")
		}
	case object:
		out := object{}
		for _, k := range slices.Sorted(maps.Keys(v)) {
			x, err := m.eval(v[k], dot, vars, false)
			if err != nil {
				return nil, err
			}
			out[k] = x
		}
		return out, nil
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			x, err := m.eval(item, dot, vars, false)
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	}
	return spec, nil
}

func (m *machine) transform(def object, path string, value any, vars object) (any, object) {
	if filter, ok := field(def, path); ok {
		return m.eval(filter, value, vars, true)
	}
	return value, nil
}

func interpret(ctx workflow.Context, in request) (result, error) {
	attempts := int32(1)
	if in.RetryDelivery {
		attempts = 2
	}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: 10 * time.Second, RetryPolicy: &temporal.RetryPolicy{MaximumAttempts: attempts}})
	if mode, ok := field(in.Def, "evaluate.mode"); ok && mode != "strict" {
		return result{Unsupported: "only strict mode is supported"}, nil
	}
	m := machine{ctx: ctx, sharedRetryWindow: in.SharedRetryWindow}
	if err := workflow.SetQueryHandler(ctx, "waiting", func() (bool, error) { return m.waiting, nil }); err != nil {
		return result{}, err
	}
	var data any
	var err object
	if in.Resume == nil {
		data, err = m.transform(in.Def, "input.from", in.Input, nil)
	} else {
		m.result = in.Resume.Trace
		m.pending = in.Resume
	}
	if err == nil {
		data, err = m.sequence(in.Def["do"].([]any), data, "/do", object{})
	}
	if m.pending != nil {
		in.Resume = m.pending
		return result{}, workflow.NewContinueAsNewError(ctx, interpret, in)
	}
	if err == nil {
		data, err = m.transform(in.Def, "output.as", data, nil)
	}
	m.Output, m.Fault = data, err
	return m.result, nil
}

func named(entry any) (string, object) {
	item := entry.(object)
	if len(item) != 1 {
		panic("expected one named task")
	}
	for name, v := range item {
		return name, v.(object)
	}
	panic("empty task")
}

func (m *machine) sequence(tasks []any, data any, base string, vars object) (any, object) {
	i := 0
	if m.pending != nil {
		i = m.pending.Index
	}
	for i < len(tasks) {
		name, task := named(tasks[i])
		path := fmt.Sprintf("%s/%d/%s", base, i, name)
		if len(m.Visits) >= 100 {
			return nil, fault("runtime", 500, "fixture visit limit")
		}
		index := len(m.Visits)
		var out any
		var next string
		var err object
		if m.pending != nil {
			saved := m.pending
			m.pending = nil
			out, next, err = m.listen(task, saved.Events)
		} else {
			m.Visits = append(m.Visits, visit{Path: path, Raw: data})
			m.Order = append(m.Order, name)
			out, next, err = m.step(task, data, path, vars, index)
		}
		if m.pending != nil {
			m.pending.Index = i
			m.pending.Trace = m.result
			return nil, nil
		}
		if err != nil {
			if err["instance"] == nil {
				err["instance"] = path
			}
			return nil, err
		}
		data = out
		switch next {
		case "", "continue":
			i++
		case "end", "exit":
			return data, nil
		default:
			i = slices.IndexFunc(tasks, func(row any) bool { n, _ := named(row); return n == next })
			if i < 0 {
				return nil, fault("configuration", 400, "unknown target "+next)
			}
		}
	}
	return data, nil
}

func (m *machine) step(task object, raw any, path string, outer object, index int) (any, string, object) {
	next, _ := task["then"].(string)
	if guard, ok := task["if"]; ok {
		value, err := m.eval(guard, raw, outer, true)
		if err != nil {
			return nil, "", err
		}
		if value == false {
			m.Visits[index].Skipped = true
			return raw, next, nil
		}
		if value != true {
			return nil, "", fault("expression", 400, "guard needs boolean")
		}
	}
	input, err := m.transform(task, "input.from", raw, outer)
	if err != nil {
		return nil, "", err
	}
	m.Visits[index].Bound = input
	m.Visits[index].Attempts++
	vars := maps.Clone(outer)
	vars["input"] = input
	out := input
	switch {
	case task["listen"] != nil:
		if !strings.HasPrefix(path, "/do/") || strings.Count(path, "/") != 3 {
			return nil, "", fault("configuration", 400, "root listen only")
		}
		return m.listen(task, nil)
	case task["wait"] != nil:
		seconds, _ := field(task, "wait.seconds")
		if e := workflow.Sleep(m.ctx, time.Duration(seconds.(float64))*time.Second); e != nil {
			return nil, "", fault("runtime", 500, e.Error())
		}
	case task["set"] != nil:
		out, err = m.eval(task["set"], input, vars, false)
	case task["raise"] != nil:
		v, _ := field(task, "raise.error")
		err = maps.Clone(v.(object))
	case task["call"] != nil || task["emit"] != nil:
		out, err = m.effect(task, input, vars, path)
	case task["try"] != nil:
		handler := task["catch"].(object)
		filter, _ := field(handler, "errors.with")
		count, _ := field(handler, "retry.limit.attempt.count")
		var started time.Time
		for n := 1; ; n++ {
			m.Visits[index].Attempts = n
			body := func() (any, object) { return m.sequence(task["try"].([]any), input, path+"/try", vars) }
			if n == 1 {
				out, err = body()
				started = workflow.Now(m.ctx)
			} else {
				out, err = m.timedRetry(handler, started, body)
			}
			if err == nil {
				break
			}
			if filter != nil && !subset(err, filter.(object)) {
				break
			}
			if count != nil && float64(n) <= count.(float64) {
				continue
			}
			if tasks, ok := handler["do"].([]any); ok {
				key, _ := handler["as"].(string)
				if key == "" {
					key = "error"
				}
				vars[key] = err
				out, err = m.sequence(tasks, input, path+"/catch/do", vars)
			} else if count == nil {
				out, err = input, nil
			}
			if handler["then"] != nil {
				next = handler["then"].(string)
			}
			break
		}
	case task["switch"] != nil:
		var fallback string
		for _, row := range task["switch"].([]any) {
			_, c := named(row)
			if c["when"] == nil {
				fallback = c["then"].(string)
				continue
			}
			var ok any
			ok, err = m.eval(c["when"], input, vars, true)
			if err != nil {
				break
			}
			if ok == true {
				fallback = c["then"].(string)
				break
			}
		}
		if fallback != "" {
			next = fallback
		}
	case task["for"] != nil:
		loop := task["for"].(object)
		var items any
		items, err = m.eval(loop["in"], input, vars, true)
		if err != nil {
			break
		}
		each, _ := loop["each"].(string)
		if each == "" {
			each = "item"
		}
		at, _ := loop["at"].(string)
		if at == "" {
			at = "index"
		}
		for i, item := range items.([]any) {
			vars[each], vars[at] = item, i
			out, err = m.sequence(task["do"].([]any), out, path+"/do", vars)
			if err != nil {
				break
			}
		}
	case task["do"] != nil:
		out, err = m.sequence(task["do"].([]any), input, path+"/do", vars)
	case task["fork"] != nil:
		out, err = m.fork(task["fork"].(object), input, path, vars)
	default:
		m.Unsupported = "task outside fixture subset at " + path
		return nil, "", fault("configuration", 400, m.Unsupported)
	}
	if err == nil {
		out, err = m.transform(task, "output.as", out, vars)
	}
	return out, next, err
}

func (m *machine) fork(spec object, input any, path string, vars object) (any, object) {
	branches := spec["branches"].([]any)
	type completion struct {
		Index int
		Value any
		Fault object
	}
	ch := workflow.NewBufferedChannel(m.ctx, len(branches))
	ctx, cancel := workflow.WithCancel(m.ctx)
	defer cancel()
	children := make([]machine, len(branches))
	defer func() {
		for i := range children {
			m.Visits = append(m.Visits, children[i].Visits...)
		}
	}()
	for i, row := range branches {
		workflow.Go(ctx, func(c workflow.Context) {
			child := &children[i]
			child.ctx = c
			name, task := named(row)
			location := fmt.Sprintf("%s/fork/branches/%d/%s", path, i, name)
			child.Visits = []visit{{Path: location, Raw: input}}
			out, _, err := child.step(task, input, location, vars, 0)
			ch.SendAsync(completion{i, out, err})
		})
	}
	results := make([]any, len(branches))
	for range branches {
		var done completion
		ch.Receive(m.ctx, &done)
		if done.Fault != nil || spec["compete"] == true {
			return done.Value, done.Fault
		}
		results[done.Index] = done.Value
	}
	return results, nil
}
