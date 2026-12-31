package ir

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

type Graph struct {
	Library map[string]json.RawMessage `json:"library,omitempty"`
	On      map[string]string          `json:"on,omitempty"`
	Version int                        `json:"version"`
	Name    string                     `json:"name"`
	Input   Type                       `json:"input"`
	Budget  int                        `json:"budget"`
	Entry   Route                      `json:"entry"`
	Types   Types                      `json:"types"`
	Nodes   []Node                     `json:"nodes"`
}
type Node struct {
	Revision    string               `json:"revision,omitempty"`
	Tree        *Tree                `json:"tree,omitempty"`
	Subscribe   string               `json:"subscribe,omitempty"`
	Mode        string               `json:"mode,omitempty"`
	Groups      map[string]Condition `json:"groups,omitempty"`
	Exit        string               `json:"exit,omitempty"`
	Body        *Body                `json:"body,omitempty"`
	Concurrency int                  `json:"concurrency,omitempty"`
	Signals     []string             `json:"signals,omitempty"`
	Timeout     int                  `json:"timeoutSeconds,omitempty"`
	ID          string               `json:"id"`
	Kind        string               `json:"kind"`
	Input       Type                 `json:"input"`
	Returns     Type                 `json:"returns,omitempty"`
	Code        string               `json:"code,omitempty"`
	Activity    string               `json:"activity,omitempty"`
	Until       string               `json:"until,omitempty"`
	MaxVisits   int                  `json:"maxVisits,omitempty"`
	Exhausted   *Route               `json:"exhausted,omitempty"`
	Failure     *Route               `json:"failure,omitempty"`
	Routes      []Route              `json:"routes,omitempty"`
}
type Route struct {
	To        string     `json:"to"`
	Case      string     `json:"case,omitempty"`
	When      *Condition `json:"when,omitempty"`
	Group     string     `json:"group,omitempty"`
	Otherwise bool       `json:"otherwise,omitempty"`
	Send      *Binding   `json:"send,omitempty"`
}
type Binding struct {
	Make     string             `json:"make,omitempty"`
	Fields   map[string]Binding `json:"fields,omitempty"`
	Ref      string             `json:"ref,omitempty"`
	Literal  json.RawMessage    `json:"literal,omitempty"`
	Template *string            `json:"template,omitempty"`
}

// The host supplies contracts. A graph cannot select a Temporal function,
// loosen retry limits or redefine the record behind a registered port.
type Contract struct {
	// A previous host schema can still execute its already-pinned graphs.
	LegacyTypes    Types
	ForkResult     Type // When set, every branch of this typed fork must run the same activity.
	Types          Types
	Input, Output  Type
	InfraAttempts  int // Temporal delivery only. Service retries belong inside the activity.
	TimeoutSeconds int
}
type Registry struct {
	Types      Types
	Activities map[string]Contract
}
type Program struct {
	graph Graph
	nodes map[string]*node
	entry edge
	keep  map[string]bool
}
type node struct {
	hierarchy *Hierarchy
	sub       *Program
	owner     string
	Node
	path           string
	result         Type
	choices        []edge
	groups         map[string]predicate
	join           edge
	limit, failure edge
	contract       Contract
}
type edge struct {
	to, variant, path string
	guard             predicate
	send              build
}

func Compile(raw []byte, reg Registry) (*Program, error) {
	var g Graph
	if err := Decode(raw, &g); err != nil {
		return nil, err
	}
	return compile(g, reg, false)
}
func compile(g Graph, reg Registry, loopBody bool) (*Program, error) {
	if g.Version != 2 || strings.TrimSpace(g.Name) == "" || g.Budget < 1 || g.Budget > 1000 {
		return nil, fmt.Errorf("expected version 2, name and budget 1..1000")
	}
	if err := g.Types.validate(); err != nil {
		return nil, err
	}
	if !g.Types.port(g.Input) || strings.Contains(string(g.Input), ":") {
		return nil, fmt.Errorf("expected named workflow input")
	}
	if err := checkLibrary(g); err != nil {
		return nil, err
	}
	p := &Program{graph: g, nodes: map[string]*node{}, keep: map[string]bool{}}
	for i, s := range g.Nodes {
		n := &node{Node: s, result: s.Input, path: fmt.Sprintf("/nodes/%d", i)}
		if !ident.MatchString(n.ID) || p.nodes[n.ID] != nil {
			return nil, fmt.Errorf("%s: invalid or duplicate node %q", n.path, n.ID)
		}
		if n.Subscribe != "" {
			if n.ID != g.Entry.To || n.Kind != "branch" || len(n.Subscribe) > 128 {
				return nil, fmt.Errorf("%s: subscribe needs a branch entry and literal subject", n.path)
			}
			for _, part := range strings.Split(n.Subscribe, ".") {
				if !ident.MatchString(part) {
					return nil, fmt.Errorf("%s: invalid subscription subject", n.path)
				}
			}
		}
		if n.Exit != "" && (!loopBody || n.Kind != "end" || n.Exit != "break" && n.Exit != "continue") {
			return nil, fmt.Errorf("%s: break and continue require a loop body end", n.path)
		}
		if (n.Mode != "" || n.Groups != nil) && len(n.Routes) == 0 {
			return nil, fmt.Errorf("%s: decision needs routes", n.path)
		}
		if err := p.kind(n, reg); err != nil {
			return nil, fmt.Errorf("%s (%s): %w", n.path, n.ID, err)
		}
		p.nodes[n.ID] = n
	}
	if err := p.interrupts(); err != nil {
		return nil, err
	}
	if err := p.control(); err != nil {
		return nil, err
	}
	if err := p.parallel(); err != nil {
		return nil, err
	}
	entry, err := p.route(g.Entry, "/entry", scope{program: p, vars: map[string]Type{"root": g.Input}}, "root")
	if err != nil {
		return nil, err
	}
	p.entry = entry
	for _, spec := range g.Nodes {
		n := p.nodes[spec.ID]
		if n.Kind == "fork" || n.Kind == "race" || n.owner != "" && n.Kind != "join" {
			continue
		}
		normal := scope{p, n.ID, map[string]Type{"root": g.Input, "input": n.Input, "out": n.result, "visits": "int"}}
		if err := n.decision(normal); err != nil {
			return nil, err
		}
		for i, r := range n.Routes {
			e, err := p.route(r, fmt.Sprintf("%s/routes/%d", n.path, i), normal, "out")
			if err != nil {
				return nil, err
			}
			n.choices = append(n.choices, e)
		}
		if n.Exhausted != nil {
			n.limit, err = p.route(*n.Exhausted, n.path+"/exhausted", scope{p, n.ID, map[string]Type{"root": g.Input, "limit": "exhausted:" + n.Input}}, "limit")
			if err != nil {
				return nil, err
			}
		}
		if n.Failure != nil {
			n.failure, err = p.route(*n.Failure, n.path+"/failure", scope{p, n.ID, map[string]Type{"root": g.Input, "input": n.Input}}, "input")
			if err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

// Kinds is also the coverage target for offline verification.
func Kinds() []string {
	return []string{"activity", "approval", "branch", "end", "fork", "join", "script", "wait", "stage", "foreach", "loop", "try", "race", "select", "call", "mapreduce"}
}

func (p *Program) kind(n *node, reg Registry) error {
	ts := p.graph.Types
	if !slices.Contains(Kinds(), n.Kind) {
		return fmt.Errorf("unknown v2 kind %q", n.Kind)
	}
	if !ts.port(n.Input) || n.MaxVisits < 0 || (n.Exhausted != nil && n.MaxVisits == 0) {
		return fmt.Errorf("invalid input or visit limit")
	}
	scoped := slices.Contains([]string{"loop", "try", "stage", "foreach"}, n.Kind)
	linked := n.Kind == "call" || n.Kind == "mapreduce"
	if (n.Kind == "call") != (n.Revision != "") || (n.Kind == "mapreduce") != (n.Tree != nil) || scoped != (n.Body != nil) || n.Kind != "foreach" && n.Concurrency != 0 ||
		n.Kind != "select" && (n.Signals != nil || n.Timeout != 0) ||
		n.Kind != "activity" && n.Activity != "" || !linked && n.Kind != "activity" && n.Kind != "try" && n.Failure != nil ||
		n.Kind != "wait" && n.Until != "" || n.Kind != "script" && n.Code != "" ||
		!linked && !scoped && !slices.Contains([]string{"script", "fork", "race", "select"}, n.Kind) && n.Returns != "" {
		return fmt.Errorf("incompatible node fields")
	}
	switch n.Kind {
	case "end", "wait":
		if len(n.Routes) != 0 || n.MaxVisits != 0 {
			return fmt.Errorf("pass boundary cannot have routes or visit limits")
		}
		if n.Kind == "wait" && ts.fields(n.Input)[n.Until] != "int" {
			return fmt.Errorf("until must name an integer Unix deadline field")
		}
		return nil
	case "branch", "approval", "join":
	case "fork", "race":
		n.result = n.Returns
	case "call", "mapreduce":
		if err := p.link(n); err != nil {
			return err
		}
	case "stage", "foreach", "try", "loop":
		if err := p.scoped(n); err != nil {
			return err
		}
	case "select":
		if len(n.Signals) == 0 || n.Timeout < 1 || n.Timeout > 86400 || !reflect.DeepEqual(ts[string(n.Returns)].Record, Fields{"event": "string"}) {
			return fmt.Errorf("select needs signals, timeoutSeconds 1..86400 and an event result")
		}
		for i, key := range n.Signals {
			if !ident.MatchString(key) || key == "timeout" || slices.Contains(n.Signals[:i], key) {
				return fmt.Errorf("invalid signal %q", key)
			}
		}
		n.result = n.Returns
	case "script":
		n.result = n.Returns
		if ts[string(n.result)].Record == nil {
			return fmt.Errorf("script must return a named record")
		}
		f, prog, err := starlark.SourceProgram(n.ID, n.Code, starlark.StringDict(nil).Has)
		if err != nil {
			return err
		}
		valid := false
		for _, stmt := range f.Stmts {
			if fn, ok := stmt.(*syntax.DefStmt); ok && fn.Name.Name == "run" && len(fn.Params) == 2 {
				_, a := fn.Params[0].(*syntax.Ident)
				_, b := fn.Params[1].(*syntax.Ident)
				valid = a && b
			}
		}
		if !valid || prog.NumLoads() != 0 {
			return fmt.Errorf("expected def run(tag, data) without imports")
		}
	case "activity":
		c, ok := reg.Activities[n.Activity]
		if !ok || c.Input != n.Input || !ts.port(c.Output) || c.InfraAttempts < 1 || c.TimeoutSeconds < 1 {
			return fmt.Errorf("unknown activity or incompatible contract for %q", n.Activity)
		}
		schemas := c.Types
		if schemas == nil {
			schemas = reg.Types
		}
		if c.LegacyTypes != nil && matchesTypes(ts, c.LegacyTypes) {
			schemas = c.LegacyTypes
		}
		for _, k := range keys(schemas) {
			if !reflect.DeepEqual(schemas[k], ts[k]) {
				return fmt.Errorf("%s differs from registered type %s", n.Activity, k)
			}
		}
		n.contract = c
		n.result = c.Output
	default:
		return fmt.Errorf("missing compiler for %q", n.Kind)
	}
	if len(n.Routes) == 0 {
		return fmt.Errorf("missing routes")
	}
	return nil
}

func (p *Program) control() error {
	if p.nodes[p.graph.Entry.To] == nil {
		return fmt.Errorf("/entry: missing target")
	}
	for _, n := range p.graph.Nodes {
		for _, r := range n.Routes {
			if p.nodes[r.To] == nil {
				return fmt.Errorf("%s: missing target %q", n.ID, r.To)
			}
		}
		for _, r := range []*Route{n.Exhausted, n.Failure} {
			if r != nil && p.nodes[r.To] == nil {
				return fmt.Errorf("%s: missing target %q", n.ID, r.To)
			}
		}
	}
	mark := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if mark[id] == 1 {
			return fmt.Errorf("unbounded cycle at %s", id)
		}
		if mark[id] == 2 {
			return nil
		}
		mark[id] = 1
		n := p.nodes[id]
		if n.MaxVisits == 0 {
			for _, r := range n.Routes {
				if err := visit(r.To); err != nil {
					return err
				}
			}
			if n.Failure != nil {
				if err := visit(n.Failure.To); err != nil {
					return err
				}
			}
		} else if n.Exhausted != nil {
			if err := visit(n.Exhausted.To); err != nil {
				return err
			}
		}
		mark[id] = 2
		return nil
	}
	for _, n := range p.graph.Nodes {
		if err := visit(n.ID); err != nil {
			return err
		}
	}
	return nil
}

// Count successful publications before the sender, saturating at two.
// Failure and exhaustion consume no output slot. Ignore guard feasibility.
func (p *Program) prior(producer, sender string) [3]bool {
	type point struct {
		id    string
		count int
	}
	q := []point{{p.graph.Entry.To, 0}}
	seen := map[point]bool{}
	var counts [3]bool
	for len(q) > 0 {
		a := q[0]
		q = q[1:]
		if seen[a] {
			continue
		}
		seen[a] = true
		if a.id == sender {
			counts[a.count] = true
		}
		n := p.nodes[a.id]
		for _, r := range []*Route{n.Exhausted, n.Failure} {
			if r != nil {
				q = append(q, point{r.To, a.count})
			}
		}
		if a.id == producer {
			a.count = min(a.count+1, 2)
		}
		for _, r := range n.Routes {
			q = append(q, point{r.To, a.count})
		}
	}
	return counts
}
func (p *Program) route(r Route, path string, s scope, def string) (e edge, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", path, err)
		}
	}()
	e = edge{to: r.To, variant: r.Case, path: path}
	if def != "out" && (r.When != nil || r.Case != "" || r.Group != "" || r.Otherwise) {
		return e, fmt.Errorf("conditional outside normal route")
	}
	if r.Case != "" {
		if !slices.Contains(p.graph.Types[string(s.vars["out"])].Union, r.Case) {
			return e, fmt.Errorf("unknown variant %s", r.Case)
		}
		s.vars = map[string]Type{"root": p.graph.Input, "input": s.vars["input"], "out": Type(r.Case), "visits": "int"}
	}
	if r.When != nil {
		e.guard, err = s.condition(*r.When)
		if err != nil {
			return e, err
		}
	}
	b := r.Send
	if b == nil {
		b = &Binding{Ref: def}
	}
	e.send, err = s.bind(*b, p.nodes[r.To].Input, "/send")
	return e, err
}

func matchesTypes(ts, required Types) bool {
	for k, d := range required {
		if !reflect.DeepEqual(ts[k], d) {
			return false
		}
	}
	return true
}

func (p *Program) FieldType(record, field string) Type { return p.graph.Types[record].Record[field] }
