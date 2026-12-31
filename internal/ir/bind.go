package ir

import (
	"encoding/json"
	"fmt"
	"strings"

	"cel.dev/cel-go/cel"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/parser/gen"
	"github.com/antlr4-go/antlr/v4"
)

type scope struct {
	program *Program
	sender  string
	vars    map[string]Type
}
type frame struct {
	vars    map[string]any
	history map[string]slot
	sources map[string]int
	step    int
	debug   *Inspection
}
type build func(frame) (any, error)
type expression func(frame) (any, uint64, error)

func (s scope) reference(ref string) (Type, build, error) {
	parts := strings.Split(ref, ".")
	key, fields := parts[0], parts[1:]
	ts := s.program.graph.Types
	typ := s.vars[key]
	previous := false
	producer := ""
	if key == "nodes" {
		if s.sender == "" || len(fields) < 2 {
			return "", nil, fmt.Errorf("invalid history reference %s", ref)
		}
		producer = fields[0]
		fields = fields[1:]
		n := s.program.nodes[producer]
		if n == nil || (n.owner != "" && n.Kind != "join") {
			return "", nil, fmt.Errorf("unknown producer %s", producer)
		}
		if fields[0] == "previous" {
			previous = true
			fields = fields[1:]
		}
		if len(fields) == 0 || fields[0] != "output" {
			return "", nil, fmt.Errorf("expected output selector in %s", ref)
		}
		fields = fields[1:]
		counts := s.program.prior(producer, s.sender)
		if (!previous && counts != [3]bool{false, true, false}) || (!counts[1] && !counts[2]) {
			return "", nil, fmt.Errorf("%s has no unique prior result or is always absent", ref)
		}
		typ = n.result
		if previous {
			typ = "optional:" + typ
		}
		s.program.keep[producer] = true
	}
	if typ == "" {
		return "", nil, fmt.Errorf("unknown binding %q", ref)
	}
	path := make([]bool, len(fields))
	optionalAt := -1
	for i, field := range fields {
		if k, arg := typ.parts(); k == "outcome" {
			switch field {
			case "tag":
				typ = "string"
			case "data":
				typ = arg
				optionalAt = i
			default:
				return "", nil, fmt.Errorf("use tag or data on %s", typ)
			}
			continue
		}
		path[i] = ts[string(typ)].Union != nil
		next := ts.fields(typ)[field]
		if next == "" {
			return "", nil, fmt.Errorf("cannot read %s on %s in %q", field, typ, ref)
		}
		typ = next
	}
	if k, _ := typ.parts(); optionalAt >= 0 && k != "optional" {
		typ = "optional:" + typ
	}
	return typ, func(f frame) (any, error) {
		value, ok := f.vars[key]
		step := f.step
		if key == "root" {
			step = 0
		}
		if producer != "" {
			prior, exists := f.history[producer]
			if !exists && previous {
				if f.debug != nil {
					f.debug.Bindings[ref] = nil
				}
				f.sources[ref] = 0
				return nil, nil
			}
			ok = exists
			step = prior.step
			value = prior.value
		}
		if !ok {
			return nil, fmt.Errorf("missing %s", ref)
		}
		for i, field := range fields {
			if i == optionalAt && value.(map[string]any)["tag"] == "Skipped" {
				value = nil
				break
			}
			if path[i] {
				value = value.(map[string]any)["data"]
			}
			value = value.(map[string]any)[field]
		}
		if f.debug != nil {
			f.debug.Bindings[ref] = value
		}
		f.sources[ref] = step
		return value, nil
	}, nil
}

func (s scope) bind(b Binding, want Type, path string) (build, error) {
	ts := s.program.graph.Types
	forms := 0
	for _, present := range []bool{b.Ref != "", b.Literal != nil, b.Make != "", b.Template != nil} {
		if present {
			forms++
		}
	}
	if forms != 1 || ((b.Make != "") != (b.Fields != nil)) {
		return nil, fmt.Errorf("%s: expected one binding form", path)
	}
	target := want
	if k, arg := want.parts(); k == "optional" {
		target = arg
	}
	var read build
	var from Type
	var err error
	switch {
	case b.Literal != nil:
		var v any
		err = Decode(b.Literal, &v)
		if err == nil {
			err = ts.check(want, v)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return func(frame) (any, error) { return v, nil }, nil
	case b.Ref != "":
		from, read, err = s.reference(b.Ref)
	case b.Template != nil:
		from = "string"
		read, err = s.template(*b.Template)
	default:
		from = Type(b.Make)
		fields := ts[b.Make].Record
		if fields == nil || len(fields) != len(b.Fields) {
			return nil, fmt.Errorf("%s: need exact fields of %s", path, b.Make)
		}
		order := keys(fields)
		children := map[string]build{}
		for _, name := range order {
			child, err := s.bind(b.Fields[name], fields[name], path+"/fields/"+name)
			if err != nil {
				return nil, err
			}
			children[name] = child
		}
		read = func(f frame) (any, error) {
			result := map[string]any{}
			for _, name := range order {
				v, err := children[name](f)
				if err != nil {
					return nil, err
				}
				result[name] = v
			}
			return result, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if !ts.assign(from, want) {
		return nil, fmt.Errorf("%s: cannot send %s to %s", path, from, want)
	}
	if ts[string(target)].Union != nil && ts[string(from)].Record != nil {
		return func(f frame) (any, error) {
			v, err := read(f)
			return map[string]any{"tag": string(from), "data": v}, err
		}, nil
	}
	return read, nil
}

// The CEL lexer respects strings, comments and braces. Expose only checked
// scalar selections as qualified identifiers, never dynamic object lookup.
func lex(src string) *gen.CELLexer {
	l := gen.NewCELLexer(antlr.NewInputStream(src))
	l.RemoveErrorListeners()
	return l
}
func (s scope) expression(src string, guard bool) (expression, error) {
	tokens := lex(src).GetAllTokens()
	var words []string
	for _, tok := range tokens {
		if tok.GetChannel() == antlr.TokenDefaultChannel {
			words = append(words, tok.GetText())
		}
	}
	opts := []cel.EnvOption{cel.OptionalTypes()}
	bindings := map[string]build{}
	for i := 0; i < len(words); i++ {
		name := words[i]
		if s.vars[name] == "" && name != "nodes" {
			continue
		}
		if name == "nodes" && guard {
			return nil, fmt.Errorf("history only available in send")
		}
		for i+2 < len(words) && words[i+1] == "." && (i+3 >= len(words) || words[i+3] != "(") {
			name += "." + words[i+2]
			i += 2
		}
		if bindings[name] != nil {
			continue
		}
		t, get, err := s.reference(name)
		if err != nil {
			return nil, err
		}
		k, arg := t.parts()
		optional := k == "optional"
		if optional {
			t = arg
		}
		ct := map[Type]*cel.Type{"string": cel.StringType, "bool": cel.BoolType, "int": cel.IntType}[t]
		if s.program.graph.Types[string(t)].Enum != nil {
			ct = cel.StringType
		}
		if ct == nil {
			return nil, fmt.Errorf("expected scalar CEL path %s, got %s", name, t)
		}
		if optional {
			ct = cel.OptionalType(ct)
		}
		opts = append(opts, cel.Variable(name, ct))
		bindings[name] = func(f frame) (any, error) {
			val, err := get(f)
			if err != nil {
				return nil, err
			}
			if n, ok := val.(json.Number); ok {
				val, _ = n.Int64()
			}
			if optional {
				if val == nil {
					return types.OptionalNone, nil
				}
				return types.OptionalOf(types.DefaultTypeAdapter.NativeToValue(val)), nil
			}
			return val, nil
		}
	}
	env, err := cel.NewEnv(opts...)
	if err != nil {
		return nil, err
	}
	ast, issues := env.Compile(src)
	if issues.Err() != nil {
		return nil, issues.Err()
	}
	output := ast.OutputType()
	if guard && output != cel.BoolType {
		return nil, fmt.Errorf("guard must return bool")
	}
	if output != cel.BoolType && output != cel.StringType && output != cel.IntType {
		return nil, fmt.Errorf("expected string, bool or int expression")
	}
	p, err := env.Program(ast, cel.CostLimit(10000))
	if err != nil {
		return nil, err
	}
	order := keys(bindings)
	return func(f frame) (any, uint64, error) {
		values := map[string]any{}
		for _, name := range order {
			v, err := bindings[name](f)
			if err != nil {
				return nil, 0, err
			}
			values[name] = v
		}
		out, info, err := p.Eval(values)
		if err != nil {
			return nil, 0, err
		}
		if f.debug != nil {
			f.debug.Evaluations = append(f.debug.Evaluations, Evaluation{src, out.Value(), *info.ActualCost()})
		}
		return out.Value(), *info.ActualCost(), nil
	}, nil
}

func (s scope) template(text string) (build, error) {
	var parts []expression
	var literal strings.Builder
	flush := func() {
		if literal.Len() == 0 {
			return
		}
		v := literal.String()
		literal.Reset()
		parts = append(parts, func(frame) (any, uint64, error) { return v, 0, nil })
	}
	for len(text) > 0 {
		switch {
		case strings.HasPrefix(text, "$$"):
			literal.WriteByte('$')
			text = text[2:]
		case strings.HasPrefix(text, "${"):
			flush()
			if len(parts) > 256 {
				return nil, fmt.Errorf("too many interpolations")
			}
			rest := []rune(text[2:])
			l := lex(string(rest))
			depth := 1
			for depth > 0 {
				tok := l.NextToken()
				switch tok.GetTokenType() {
				case antlr.TokenEOF:
					return nil, fmt.Errorf("unterminated template")
				case gen.CELLexerLBRACE:
					depth++
				case gen.CELLexerRBRACE:
					depth--
				}
				if depth == 0 {
					expr, err := s.expression(string(rest[:tok.GetStart()]), false)
					if err != nil {
						return nil, err
					}
					parts = append(parts, expr)
					text = string(rest[tok.GetStop()+1:])
				}
			}
		default:
			literal.WriteByte(text[0])
			text = text[1:]
		}
	}
	flush()
	return func(f frame) (any, error) {
		var buf strings.Builder
		var cost uint64
		for _, part := range parts {
			val, used, err := part(f)
			if err != nil {
				return nil, err
			}
			cost += used
			fmt.Fprint(&buf, val)
			if cost > 10000 || buf.Len() > 65536 {
				return nil, fmt.Errorf("template budget exceeded")
			}
		}
		return buf.String(), nil
	}, nil
}
