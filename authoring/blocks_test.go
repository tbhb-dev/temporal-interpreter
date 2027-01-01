package authoring

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsimple"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// HCL supplies the block decoder and ranges. This host supplies the group
// semantics, default and mapping from expanded paths to the original edit.
func blocks(source string) ([]byte, map[string]hcl.Range, error) {
	var file struct {
		Property struct {
			Name     string    `hcl:"name,label"`
			Question string    `hcl:"answer_of"`
			Pos      hcl.Range `hcl:"answer_of,attr_value_range"`
		} `hcl:"property,block"`
		Group struct {
			Receive string `hcl:"receive"`
			Routes  []struct {
				Event string    `hcl:"event,label"`
				To    string    `hcl:"to"`
				Pos   hcl.Range `hcl:"to,attr_value_range"`
			} `hcl:"on,block"`
			Waits []struct {
				Name    string    `hcl:"name,label"`
				Label   hcl.Range `hcl:"name,label_range"`
				Minutes *int      `hcl:"within_minutes,optional"`
				Pos     hcl.Range `hcl:"within_minutes,attr_value_range"`
			} `hcl:"wait,block"`
		} `hcl:"waits,block"`
		Steps []struct {
			Name string    `hcl:"name,label"`
			Read *string   `hcl:"read,optional"`
			Pos  hcl.Range `hcl:"read,attr_value_range"`
		} `hcl:"step,block"`
	}
	if err := hclsimple.Decode("waits.hcl", []byte(source), nil, &file); err != nil {
		return nil, nil, err
	}
	prop := file.Property
	properties := map[string]any{prop.Name: map[string]string{"answerOf": prop.Question}}
	positions := map[string]hcl.Range{"properties." + prop.Name + ".answerOf": prop.Pos}
	steps := map[string]any{}
	for _, w := range file.Group.Waits {
		if _, ok := steps[w.Name]; ok {
			return nil, nil, fmt.Errorf("%s: duplicate wait %q", w.Label.String(), w.Name)
		}
		minutes := 30
		if w.Minutes != nil {
			minutes = *w.Minutes
			positions["steps."+w.Name+".withinMinutes"] = w.Pos
		}
		routes := map[string]string{}
		for _, r := range file.Group.Routes {
			if _, ok := routes[r.Event]; ok {
				return nil, nil, fmt.Errorf("duplicate route %q", r.Event)
			}
			routes[r.Event] = r.To
			positions["steps."+w.Name+".on."+r.Event] = r.Pos
		}
		steps[w.Name] = map[string]any{"receive": file.Group.Receive, "withinMinutes": minutes, "on": routes}
	}
	for _, s := range file.Steps {
		if _, ok := steps[s.Name]; ok {
			return nil, nil, fmt.Errorf("duplicate step %q", s.Name)
		}
		body := map[string]string{}
		if s.Read != nil {
			body["read"] = *s.Read
			positions["steps."+s.Name+".read"] = s.Pos
		}
		steps[s.Name] = body
	}
	raw, err := json.Marshal(map[string]any{"properties": properties, "steps": steps})
	return raw, positions, err
}

func TestBlockDeadline(t *testing.T) {
	src := strings.Replace(read(t, "waits.hcl"), `wait "review" {}`, `wait "review" { within_minutes = 20 }`, 1)
	raw, _, err := blocks(src)
	if err != nil {
		t.Fatal(err)
	}
	control := strings.Replace(read(t, "waits.json"), "Minutes\": 30", "Minutes\": 20", 1)
	if !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(control))) {
		t.Fatal(string(raw))
	}
}

// Five equivalent spellings need different editor actions. Keep source bytes
// including the comment, emoji and line endings around the replacement.
func TestBlockDefaultOrigin(t *testing.T) {
	const file = "waits.hcl"
	source := read(t, file)
	control := read(t, "waits.json")
	changed := strings.Replace(control, `Minutes": 30`, `Minutes": 20`, 1)
	for _, tc := range []struct {
		name, expr string
		start, end int
		mapped     bool
	}{
		{"omitted", "", 28, 28, false},
		{"explicit-null", "null", 44, 48, false},
		{"literal", "30", 44, 46, true},
		{"arithmetic", "5 * 6", 44, 49, true},
		{"conditional", "true ? 30 : 5", 44, 57, true},
	} {
		expr := tc.expr
		t.Run(tc.name, func(t *testing.T) {
			field := ""
			if expr != "" {
				field = "within_minutes = " + expr
			}
			src := strings.Replace(source, `wait "review" {}`, `wait "review" { /* 💡 */ `+field+" }", 1)
			src = strings.ReplaceAll(src, "\n", "\r\n")
			raw, positions, err := blocks(src)
			if err != nil || !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(control))) {
				t.Fatal(err, string(raw))
			}
			_, mapped := positions["steps.review.withinMinutes"]
			f, d := hclsyntax.ParseConfig([]byte(src), file, hcl.InitialPos)
			if d.HasErrors() {
				t.Fatal(d)
			}
			wait := f.Body.(*hclsyntax.Body).Blocks[1].Body.Blocks[2]
			if wait.Type != "wait" || wait.Labels[0] != "review" {
				t.Fatal(wait)
			}
			i := wait.CloseBraceRange.Start.Byte
			edit := span{file, i, i}
			replacement := "within_minutes = 20 "
			if attr := wait.Body.Attributes["within_minutes"]; attr != nil {
				r := attr.Expr.Range()
				edit = span{file, r.Start.Byte, r.End.Byte}
				replacement = "20"
			}
			snapshot := map[string]string{file: src}
			loc, ok := edit.editor(snapshot, snapshot)
			if !ok || loc != [4]int{7, tc.start, 7, tc.end} || mapped != tc.mapped || src[edit.start:edit.end] != expr {
				t.Fatal(edit, loc)
			}
			if expr == "null" {
				// An absent expansion range does not imply an absent attribute.
				if _, _, err := blocks(src[:i] + "within_minutes = 20 " + src[i:]); err == nil || !strings.Contains(err.Error(), "Invalid single-argument block definition") {
					t.Fatal(err)
				}
				omitted := strings.Replace(src, field, "", 1)
				if _, ok := edit.editor(snapshot, map[string]string{file: omitted}); ok {
					t.Fatal("accepted stale range")
				}
			}
			patched := src[:edit.start] + replacement + src[edit.end:]
			raw, _, err = blocks(patched)
			if err != nil || !reflect.DeepEqual(exactTree(t, raw), exactTree(t, []byte(changed))) {
				t.Fatal(err, patched)
			}
			t.Logf("expr=%q mapped=%t edit=%v", expr, mapped, loc)
		})
	}
}
