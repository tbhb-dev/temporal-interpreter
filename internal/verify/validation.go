package verify

import (
	"fmt"
	"maps"
	"slices"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Check runs extra authoring checks outside the replay-sensitive compiler.
func Check(d engine.Definition) (*engine.Program, map[string]*cedar.PolicySet, error) {
	p, err := engine.Compile(d)
	if err != nil {
		return nil, nil, err
	}
	for _, n := range d.Nodes {
		if n.Kind != "script" {
			continue
		}
		file, prog, err := starlark.SourceProgram(n.ID, n.Code, starlark.StringDict(nil).Has)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", n.ID, err)
		}
		if prog.NumLoads() != 0 {
			return nil, nil, fmt.Errorf("%s: load is unavailable in the worker", n.ID)
		}
		valid := false
		for _, stmt := range file.Stmts {
			if fn, ok := stmt.(*syntax.DefStmt); ok && fn.Name.Name == "run" && len(fn.Params) == 2 {
				_, a := fn.Params[0].(*syntax.Ident)
				_, b := fn.Params[1].(*syntax.Ident)
				valid = a && b
			}
		}
		if !valid {
			return nil, nil, fmt.Errorf("%s: expected def run(tag, data) with two positional parameters", n.ID)
		}
	}
	sets, err := policies(d)
	return p, sets, err
}

// Contracts exports one closed record per tag. Node input and normal output
// ports refer to those records by name, so large unions share definitions.
func Contracts(d engine.Definition) map[string]any {
	defs := map[string]any{}
	for tag, record := range d.Types {
		fields := map[string]any{}
		for name, t := range record {
			switch t {
			case "int":
				fields[name] = map[string]any{"type": "integer", "minimum": -9007199254740991, "maximum": 9007199254740991}
			case "bool":
				fields[name] = map[string]string{"type": "boolean"}
			default:
				fields[name] = map[string]string{"type": t}
			}
		}
		defs[tag] = closed(map[string]any{"tag": map[string]string{"const": tag}, "data": closed(fields)})
	}
	ports := map[string]any{}
	for _, n := range d.Nodes {
		out := n.Accept
		if n.Returns != "" {
			out = []string{n.Returns}
		}
		ports[n.ID] = map[string][]string{"input": n.Accept, "output": out}
	}
	return map[string]any{"records": defs, "nodes": ports}
}

func closed(fields map[string]any) map[string]any {
	schema := map[string]any{"type": "object", "properties": fields, "additionalProperties": false}
	if len(fields) > 0 {
		schema["required"] = slices.Sorted(maps.Keys(fields))
	}
	return schema
}
