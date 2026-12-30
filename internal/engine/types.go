// Package engine defines the executable language. It has no Temporal or storage dependencies.
package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

type Definition struct {
	Version int               `json:"version"`
	Name    string            `json:"name"`
	Types   map[string]Record `json:"types"`
	Entry   string            `json:"entry"`
	Budget  int               `json:"budget"`
	Nodes   []Node            `json:"nodes"`
}

type Record map[string]string

// An input accepts a union of named records. Tag is the discriminator.
type Value struct {
	Tag  string         `json:"tag"`
	Data map[string]any `json:"data"`
}

type Node struct {
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	Accept    []string `json:"accept"`
	Returns   string   `json:"returns,omitempty"`
	Code      string   `json:"code,omitempty"`
	MaxVisits int      `json:"maxVisits,omitempty"`
	Exhausted string   `json:"exhausted,omitempty"`
	Routes    []Route  `json:"routes,omitempty"`
}

type Route struct {
	When string `json:"when,omitempty"`
	To   string `json:"to"`
}

func Decode(data []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one JSON value")
	}
	return nil
}

func (d Definition) Check(v Value, allowed []string) error {
	fields, ok := d.Types[v.Tag]
	if !ok || !slices.Contains(allowed, v.Tag) {
		return fmt.Errorf("unexpected tag %q, want %v", v.Tag, allowed)
	}
	if v.Data == nil || len(v.Data) != len(fields) {
		return fmt.Errorf("expected exact fields of %s", v.Tag)
	}
	for name, t := range fields {
		if !matches(t, v.Data[name]) {
			return fmt.Errorf("%s.%s must be %s", v.Tag, name, t)
		}
	}
	return nil
}

func matches(t string, x any) bool {
	switch t {
	case "string":
		_, ok := x.(string)
		return ok
	case "bool":
		_, ok := x.(bool)
		return ok
	case "int":
		switch n := x.(type) {
		case float64:
			return n >= -9007199254740991 && n <= 9007199254740991 && float64(int64(n)) == n
		case int:
			return n >= -9007199254740991 && n <= 9007199254740991
		}
	}
	return false
}
