package ows

import (
	"fmt"
	"strings"
	"testing"
)

// These are host regression checks, separate from the released assertions.
func TestStrictControls(t *testing.T) {
	run := strictRunner(t)
	data := object{"id": 7, "text": ` ${ error("data") } `}
	for _, mode := range []string{"default", "strict"} {
		for _, c := range []struct {
			name, body, kind string
			want             any
		}{
			{"bare guard", `{if: '.id == 7', set: {x: ok}}`, "configuration", nil},
			{"bare transform", `{input: {from: '.id'}, set: {x: ok}}`, "configuration", nil},
			{"bare output", `{set: {id: 7}, output: {as: '.id'}}`, "configuration", nil},
			{"literal and data", `{set: {literal: '.id', copy: '${ .text }', evaluated: ' ${ .id } '}}`, "", object{"literal": ".id", "copy": data["text"], "evaluated": 7}},
			{"object transform", `{set: {id: 7}, output: {as: {literal: '.id', value: '${ .id }'}}}`, "", object{"literal": ".id", "value": 7}},
			{"inline array", `{for: {in: ['.id']}, do: [{item: {set: {value: '${ $item }'}}}]}`, "", object{"value": ".id"}},
			{"late error", `{set: {id: 7}, output: {as: '${ 1, error("boom") }'}}`, "expression", nil},
		} {
			def := decode(t, header+"  - probe: "+c.body).(object)
			if mode == "strict" {
				def["evaluate"] = object{"mode": mode}
			}
			r := run(request{Def: def, Input: data})
			if r.Unsupported != "" || encoded(r.Output) != encoded(c.want) || len(r.Visits) == 0 {
				t.Fatal(mode, c.name, r)
			}
			if c.kind == "" {
				if r.Fault != nil {
					t.Fatal(mode, c.name, r)
				}
			} else if !subset(r.Fault, object{"type": errorsURL + c.kind, "status": 400}) || c.kind == "expression" && !strings.Contains(fmt.Sprint(r.Fault["title"]), "boom") {
				t.Fatal(mode, c.name, r)
			}
		}
	}
	// With the old use.evaluate.mode lookup this silently ran as strict.
	def := decode(t, guarded).(object)
	def["evaluate"] = object{"mode": "loose"}
	if r := run(request{Def: def}); r.Unsupported == "" || len(r.Visits) != 0 {
		t.Fatal(r)
	}
}
