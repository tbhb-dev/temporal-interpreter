package authoring

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsimple"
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
	var got, want any
	if json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(control), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(string(raw))
	}
}
