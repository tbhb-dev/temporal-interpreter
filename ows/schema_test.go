package ows

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/dlclark/regexp2"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// The published schema uses lookahead, outside Go regexp's grammar.
type pattern struct{ *regexp2.Regexp }

func (p pattern) MatchString(s string) bool {
	ok, err := p.Regexp.MatchString(s)
	return err == nil && ok
}

func releaseSchema(t *testing.T) *jsonschema.Schema {
	file := os.Getenv("OWS_SCHEMA")
	if file == "" {
		return nil
	}
	b, err := os.ReadFile(file)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != "a2d181c56b1328b1f94fdf7086d15980f640352405b0811389704242a321f1c9" {
		t.Fatal("expected released schema", err)
	}
	c := jsonschema.NewCompiler()
	c.UseRegexpEngine(func(s string) (jsonschema.Regexp, error) {
		r, err := regexp2.Compile(s, regexp2.ECMAScript)
		if err != nil {
			return nil, err
		}
		return pattern{r}, nil
	})
	v := decode(t, string(b)).(object)
	id := v["$id"].(string)
	if err := c.AddResource(id, v); err != nil {
		t.Fatal(err)
	}
	schema, err := c.Compile(id)
	if err != nil {
		t.Fatal(err)
	}
	return schema
}
