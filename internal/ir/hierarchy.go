package ir

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
)

// Tree describes a finite partition plan. A mapper consumes one contiguous
// batch. A reducer consumes ordered summaries, including an empty list.
type Tree struct {
	Mapper      string `json:"mapper"`
	Reducer     string `json:"reducer"`
	Recovery    string `json:"recovery,omitempty"`
	Fanout      int    `json:"fanout"`
	LeafSize    int    `json:"leafSize"`
	MaxDepth    int    `json:"maxDepth"`
	MaxChildren int    `json:"maxChildren"`
	Concurrency int    `json:"concurrency"`
	Partial     bool   `json:"partial,omitempty"`
}

type Child struct {
	Revision   string
	Definition json.RawMessage
	Input      Type `json:"input,omitempty"`
	Output     Type `json:"output,omitempty"`
}
type Hierarchy struct {
	Tree                       *Tree
	Primary, Reducer, Recovery Child
	Returns                    string
}

// Revisions use the same canonical JSON as the server. Recheck embedded
// revisions on every compile, including offline runs and Temporal replays.
func Revision(raw json.RawMessage) (string, []byte, error) {
	var obj map[string]any
	if err := Decode(raw, &obj); err != nil {
		return "", nil, err
	}
	b, err := json.Marshal(obj)
	return fmt.Sprintf("%x", sha256.Sum256(b)), b, err
}

func (g Graph) References() []string {
	refs := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Revision != "" {
			refs[n.Revision] = true
		}
		if n.Tree != nil {
			refs[n.Tree.Mapper] = true
			refs[n.Tree.Reducer] = true
			if n.Tree.Recovery != "" {
				refs[n.Tree.Recovery] = true
			}
		}
	}
	return keys(refs)
}

func checkLibrary(g Graph) error {
	refs := g.References()
	if len(refs) > 16 || len(g.Library) != len(refs) {
		return fmt.Errorf("library must contain exactly the requested child revisions (up to 16)")
	}
	for _, id := range refs {
		raw, ok := g.Library[id]
		if !ok {
			return fmt.Errorf("missing child revision %q", id)
		}
		actual, canonical, err := Revision(raw)
		if len(canonical) > 64<<10 {
			return fmt.Errorf("oversized child revision %q", id)
		}
		if err != nil || actual != id {
			return fmt.Errorf("child revision mismatch for %q", id)
		}
	}
	return nil
}

func (p *Program) linkedChild(id string, input, output Type) (Child, error) {
	raw := p.graph.Library[id]
	var g Graph
	if err := Decode(raw, &g); err != nil {
		return Child{}, err
	}
	if len(g.Library) > 0 || len(g.On) > 0 || g.Budget > 64 || g.Input != input {
		return Child{}, fmt.Errorf("expected a pure child with input %s and budget up to 64", input)
	}
	// Compare the full transitive structure at both ports. Internal declarations
	// can differ from the parent's and are private to the revision.
	seen := map[Type]bool{}
	var check func(Type) error
	check = func(t Type) error {
		if seen[t] {
			return nil
		}
		seen[t] = true
		if _, arg := t.parts(); arg != "" {
			return check(arg)
		}
		d := p.graph.Types[string(t)]
		if !reflect.DeepEqual(d, g.Types[string(t)]) {
			return fmt.Errorf("child declaration differs for %s", t)
		}
		for _, key := range keys(d.Record) {
			if err := check(d.Record[key]); err != nil {
				return err
			}
		}
		for _, v := range d.Union {
			if err := check(Type(v)); err != nil {
				return err
			}
		}
		return nil
	}
	for _, t := range []Type{input, output} {
		if p.graph.Types[string(t)].Record == nil {
			return Child{}, fmt.Errorf("child ports require named records")
		}
		if err := check(t); err != nil {
			return Child{}, err
		}
	}
	end := false
	for _, n := range g.Nodes {
		if n.Subscribe != "" {
			return Child{}, fmt.Errorf("child cannot subscribe")
		}
		switch n.Kind {
		case "script", "branch":
		case "end":
			if n.Input != output {
				return Child{}, fmt.Errorf("child end must return %s", output)
			}
			end = true
		default:
			return Child{}, fmt.Errorf("unsupported child node %s", n.Kind)
		}
	}
	if !end {
		return Child{}, fmt.Errorf("missing child end")
	}
	if _, err := compile(g, Registry{}, false); err != nil {
		return Child{}, fmt.Errorf("child %s: %w", g.Name, err)
	}
	return Child{id, raw, input, output}, nil
}

func (p *Program) link(n *node) error {
	h := &Hierarchy{Tree: n.Tree, Returns: string(n.Returns)}
	n.hierarchy, n.result = h, n.Returns
	var err error
	t := n.Tree
	if t == nil {
		h.Primary, err = p.linkedChild(n.Revision, n.Input, n.Returns)
		return err
	}
	if t.Fanout < 2 || t.Fanout > 8 || t.MaxDepth < 1 || t.MaxDepth > 8 || t.LeafSize < 1 || t.LeafSize > 64 || t.MaxChildren < 1 || t.MaxChildren > 1024 || t.Concurrency < 1 || t.Concurrency > 16 {
		return fmt.Errorf("tree requires fanout 2..8, maxDepth 1..8, leafSize 1..64, maxChildren 1..1024 and concurrency 1..16")
	}
	ts := p.graph.Types
	batch := ts[string(n.Input)].Record
	result := ts[string(n.Returns)].Record
	k, item := batch["items"].parts()
	summary := result["value"]
	if len(batch) != 1 || k != "list" || ts[string(item)].Record == nil || len(result) != 3 || ts[string(summary)].Record == nil || result["failed"] != "list:int" || result["recovered"] != "list:int" {
		return fmt.Errorf("tree expects {items: list of records} and returns {value: record, failed: list of int, recovered: list of int}")
	}
	h.Primary, err = p.linkedChild(t.Mapper, n.Input, summary)
	if err != nil {
		return fmt.Errorf("mapper: %w", err)
	}
	if t.Recovery != "" {
		h.Recovery, err = p.linkedChild(t.Recovery, n.Input, summary)
		if err != nil {
			return fmt.Errorf("recovery: %w", err)
		}
	}
	var reducer Graph
	if err = Decode(p.graph.Library[t.Reducer], &reducer); err != nil {
		return err
	}
	if !reflect.DeepEqual(ts[string(reducer.Input)].Record, Fields{"items": "list:" + summary}) {
		return fmt.Errorf("reducer needs items of %s", summary)
	}
	h.Reducer, err = p.linkedChild(t.Reducer, reducer.Input, summary)
	return err
}

func (p *Program) Hierarchy(id string) Hierarchy { return *p.nodes[id].hierarchy }
