// Package ir is the v2 compiler and deterministic, single-pass interpreter.
// Programs own the decoded graph. Temporal and offline verification both
// supply explicit effect completions to the same transition function.
package ir

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
)

type Value = engine.Value
type Type string // named type, or a constructor and argument separated by ":"
type Fields map[string]Type
type Decl struct {
	Record Fields   `json:"record,omitempty"`
	Union  []string `json:"union,omitempty"`
	Enum   []string `json:"enum,omitempty"`
}
type Types map[string]Decl

var ident = regexp.MustCompile("^[a-zA-Z_][a-zA-Z_0-9]*$")

func keys[M ~map[string]T, T any](m M) []string { return slices.Sorted(maps.Keys(m)) }
func (t Type) parts() (string, Type)            { k, v, _ := strings.Cut(string(t), ":"); return k, Type(v) }
func (t Type) MarshalJSON() ([]byte, error) {
	k, arg := t.parts()
	if arg != "" {
		return json.Marshal(map[string]Type{k: arg})
	}
	return json.Marshal(k)
}
func (t *Type) UnmarshalJSON(data []byte) error {
	var name string
	if json.Unmarshal(data, &name) == nil && ident.MatchString(name) {
		*t = Type(name)
		return nil
	}
	var op map[string]Type
	if json.Unmarshal(data, &op) != nil || len(op) != 1 {
		return fmt.Errorf("expected type name or one type constructor")
	}
	for k, v := range op {
		switch k {
		case "optional", "list", "map", "artifact", "exhausted", "outcome":
			*t = Type(k + ":" + string(v))
		default:
			return fmt.Errorf("unknown constructor %s", k)
		}
	}
	return nil
}

// Decode rejects duplicate keys before the normal decoder could lose them.
// UseNumber retains the spelling of integer tokens, including exponents.
func Decode(raw []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return fmt.Errorf("JSON nesting exceeds 64")
		}
		tok, err := d.Token()
		if err != nil {
			return err
		}
		if tok != json.Delim('{') && tok != json.Delim('[') {
			return nil
		}
		seen := map[string]bool{}
		for d.More() {
			if tok == json.Delim('{') {
				key, err := d.Token()
				if err != nil {
					return err
				}
				k := key.(string)
				if seen[k] {
					return fmt.Errorf("duplicate key %q", k)
				}
				seen[k] = true
			}
			if err := walk(depth + 1); err != nil {
				return err
			}
		}
		_, err = d.Token()
		return err
	}
	if err := walk(0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("expected one JSON value")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	d.DisallowUnknownFields()
	return d.Decode(dst)
}

func (ts Types) validate() error {
	mark := map[string]int{}
	var resolve func(Type) error
	resolve = func(t Type) error {
		k, v := t.parts()
		if v != "" {
			if k == "outcome" && ts[string(v)].Record == nil {
				return fmt.Errorf("outcome needs a named record")
			}
			if k == "exhausted" || (k == "optional" && strings.HasPrefix(string(v), "optional:")) {
				return fmt.Errorf("invalid nested type %s", t)
			}
			return resolve(v)
		}
		if k == "int" || k == "bool" || k == "string" {
			return nil
		}
		if mark[k] == 1 {
			return fmt.Errorf("recursive type %s", k)
		}
		if mark[k] == 2 {
			return nil
		}
		d, ok := ts[k]
		if !ok {
			return fmt.Errorf("unknown type %q", k)
		}
		mark[k] = 1
		switch {
		case d.Record != nil && d.Union == nil && d.Enum == nil:
			for _, name := range keys(d.Record) {
				if !ident.MatchString(name) {
					return fmt.Errorf("bad field %q", name)
				}
				if err := resolve(d.Record[name]); err != nil {
					return fmt.Errorf("%s.%s: %w", k, name, err)
				}
			}
		case d.Record == nil && ((len(d.Union) > 0 && d.Enum == nil) || (len(d.Enum) > 0 && d.Union == nil)):
			seen := map[string]bool{}
			for _, s := range slices.Concat(d.Union, d.Enum) {
				if s == "" || seen[s] {
					return fmt.Errorf("invalid or duplicate member of %s", k)
				}
				seen[s] = true
				if d.Union != nil {
					if ts[s].Record == nil {
						return fmt.Errorf("%s must be a record variant", s)
					}
					if err := resolve(Type(s)); err != nil {
						return err
					}
				}
			}
		default:
			return fmt.Errorf("expected one record, union or enum for %s", k)
		}
		mark[k] = 2
		return nil
	}
	for _, k := range keys(ts) {
		if !ident.MatchString(k) || slices.Contains([]string{"int", "bool", "string", "Exhausted", "exhausted", "outcome", "optional", "list", "map", "artifact"}, k) {
			return fmt.Errorf("invalid type name %q", k)
		}
		if err := resolve(Type(k)); err != nil {
			return err
		}
	}
	return nil
}
func (ts Types) port(t Type) bool {
	k, arg := t.parts()
	if k == "outcome" && arg != "" {
		return ts[string(arg)].Record != nil
	}
	if k == "exhausted" {
		k = string(arg)
	}
	return ts[k].Record != nil || ts[k].Union != nil
}
func (ts Types) assign(from, to Type) bool {
	if from == to {
		return true
	}
	if k, arg := to.parts(); k == "optional" {
		return ts.assign(from, arg)
	}
	variants := ts[string(to)].Union
	if len(variants) == 0 {
		return false
	}
	if sub := ts[string(from)].Union; sub != nil {
		for _, v := range sub {
			if !slices.Contains(variants, v) {
				return false
			}
		}
		return true
	}
	return slices.Contains(variants, string(from))
}
func (ts Types) fields(t Type) Fields {
	k, arg := t.parts()
	switch k {
	case "exhausted":
		return Fields{"attempted": arg, "node": "string", "visits": "int", "maxVisits": "int"}
	case "artifact":
		return Fields{"id": "string", "digest": "string", "bytes": "int", "mediaType": "string", "schema": "string"}
	}
	d := ts[string(t)]
	if d.Union == nil {
		return d.Record
	}
	common := maps.Clone(ts[d.Union[0]].Record)
	for _, variant := range d.Union[1:] {
		for f, v := range common {
			if ts[variant].Record[f] != v {
				delete(common, f)
			}
		}
	}
	return common
}
func (ts Types) check(t Type, x any) error {
	k, arg := t.parts()
	switch k {
	case "outcome":
		m, ok := x.(map[string]any)
		if !ok || len(m) != 2 {
			break
		}
		data, ok := m["data"].(map[string]any)
		if !ok || data == nil {
			break
		}
		switch m["tag"] {
		case "Completed":
			return ts.check(arg, data)
		case "Skipped":
			if len(data) == 0 {
				return nil
			}
		}
	case "optional":
		if x == nil {
			return nil
		}
		return ts.check(arg, x)
	case "list":
		if list, ok := x.([]any); ok {
			for i, v := range list {
				if err := ts.check(arg, v); err != nil {
					return fmt.Errorf("[%d]: %w", i, err)
				}
			}
			return nil
		}
	case "map":
		if m, ok := x.(map[string]any); ok {
			for _, key := range keys(m) {
				if err := ts.check(arg, m[key]); err != nil {
					return err
				}
			}
			return nil
		}
	case "int":
		if n, ok := x.(json.Number); ok {
			if i, err := n.Int64(); err == nil && i >= -9007199254740991 && i <= 9007199254740991 {
				return nil
			}
		}
	case "bool":
		if _, ok := x.(bool); ok {
			return nil
		}
	case "string":
		if _, ok := x.(string); ok {
			return nil
		}
	default:
		d := ts[string(t)]
		if d.Enum != nil {
			if v, ok := x.(string); ok && slices.Contains(d.Enum, v) {
				return nil
			}
			break
		}
		m, ok := x.(map[string]any)
		if !ok || m == nil {
			break
		}
		if d.Union != nil {
			tag, _ := m["tag"].(string)
			if len(m) != 2 || !slices.Contains(d.Union, tag) {
				break
			}
			return ts.check(Type(tag), m["data"])
		}
		fields := ts.fields(t)
		if len(fields) != len(m) {
			return fmt.Errorf("expected exact fields of %s", t)
		}
		for _, name := range keys(fields) {
			val, ok := m[name]
			if !ok {
				return fmt.Errorf("missing %s.%s", t, name)
			}
			if err := ts.check(fields[name], val); err != nil {
				return fmt.Errorf("%s.%s: %w", t, name, err)
			}
		}
		return nil
	}
	return fmt.Errorf("expected %s", t)
}

func envelope(v Value) any { return map[string]any{"tag": v.Tag, "data": v.Data} }
func (ts Types) wrap(t Type, x any) Value {
	if k, _ := t.parts(); k == "outcome" || ts[string(t)].Union != nil {
		m := x.(map[string]any)
		return Value{Tag: m["tag"].(string), Data: m["data"].(map[string]any)}
	}
	tag := string(t)
	if k, _ := t.parts(); k == "exhausted" {
		tag = "Exhausted"
	}
	return Value{Tag: tag, Data: x.(map[string]any)}
}
func (ts Types) unpack(t Type, v Value) any {
	if k, _ := t.parts(); k == "outcome" || ts[string(t)].Union != nil {
		return envelope(v)
	}
	return v.Data
}
func (ts Types) snapshot(t Type, v Value) (Value, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return Value{}, err
	}
	var out Value
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err = dec.Decode(&out); err != nil {
		return Value{}, err
	}
	k, _ := t.parts()
	if k == "outcome" {
		return out, ts.check(t, envelope(out))
	}
	if (k == "exhausted" && out.Tag != "Exhausted") || (k != "exhausted" && (ts[out.Tag].Record == nil || !ts.assign(Type(out.Tag), t))) {
		return Value{}, fmt.Errorf("unexpected tag %q, want %s", out.Tag, t)
	}
	return out, ts.check(t, ts.unpack(t, out))
}
