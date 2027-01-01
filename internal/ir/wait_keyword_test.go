package ir

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestWaitKeyword(t *testing.T) {
	for _, id := range []string{"retry", "if", "for", "let", "in", "true", "false", "null", "_retry"} {
		ref := "nodes." + id + ".output.event"
		for _, form := range []string{"ref", "template"} {
			value := ref
			if form == "template" {
				value = "${" + ref + "}"
			}
			raw := fmt.Sprintf(`{"version":2,"name":"Name","input":"Decision","entry":{"to":%[1]q},"budget":3,"types":{"Decision":{"record":{"event":"string"}}},"nodes":[
 {"id":%[1]q,"kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":30,"routes":[{"to":"read"}]},
 {"id":"read","kind":"branch","input":"Decision","routes":[{"to":"done","send":{"make":"Decision","fields":{"event":{%[2]q:%[3]q}}}}]},
 {"id":"done","kind":"end","input":"Decision"}]}`, id, form, value)
			p, err := Compile([]byte(raw), Registry{})
			t.Log(id, form, err)
			if form == "template" && (id == "in" || id == "true" || id == "false" || id == "null") {
				if err == nil || !strings.Contains(err.Error(), "/send/fields/event") || !strings.Contains(err.Error(), "<input>:1:7") {
					t.Fatal(id, err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			s, err := p.Start(Value{Tag: "Decision", Data: map[string]any{"event": "start"}}, "fixture", 0)
			if err != nil {
				t.Fatal(err)
			}
			for !s.Done() {
				c, err := p.Current(s)
				if err != nil {
					t.Fatal(err)
				}
				var out Value
				if c.Kind == "select" {
					out, err = p.Selection(c, "answered")
					if err != nil {
						t.Fatal(err)
					}
				}
				if c.ID == "done" && c.Input.Data["event"] != "answered" {
					t.Fatal(c.Input)
				}
				tr, err := p.Complete(s, c.Token, out, false)
				if err != nil || c.ID == "read" && tr.Sources[ref] != 1 {
					t.Fatal(err, tr.Sources)
				}
			}
		}
	}
}

func TestWaitKeywordLocation(t *testing.T) {
	const graph = `{"version":2,"name":"Name","input":"Decision","entry":{"to":"true"},"budget":3,"types":{"Decision":{"record":{"event":"string"}}},"nodes":[
 {"id":"true","kind":"select","input":"Decision","returns":"Decision","signals":["answered"],"timeoutSeconds":30,"routes":[{"to":"read"}]},
 {"id":"read","kind":"branch","input":"Decision","routes":[{"to":"done","send":{"make":"Decision","fields":{"event":{"template":"%s"}}}}]},
 {"id":"done","kind":"end","input":"Decision"}]}`
	const expr = "${'💡' + nodes.true.output.event}"
	var diagnostic string
	for _, tc := range []struct {
		src, label          string
		byteStart, utfStart int
	}{
		{expr + " $" + expr, "true", 146, 144},
		{"$" + expr + " " + expr, "true", 183, 179},
		{strings.ReplaceAll("$"+expr+" "+expr, "true", `\u0074rue`), `\u0074rue`, 188, 184},
	} {
		raw := fmt.Sprintf(graph, tc.src)
		_, err := Compile([]byte(raw), Registry{})
		if err == nil || !strings.Contains(err.Error(), "<input>:1:13") {
			t.Fatal(tc.src, err)
		}
		if diagnostic == "" {
			diagnostic = err.Error()
		}
		if err.Error() != diagnostic {
			t.Fatal(err)
		}
		line := strings.Split(raw, "\n")[2]
		// Try both candidate edits. Only the live interpolation must
		// follow the renamed producer. The other is displayed literally.
		for _, start := range []int{strings.Index(line, tc.label), strings.LastIndex(line, tc.label)} {
			updated := line[:start] + "retry" + line[start+len(tc.label):]
			renamed := strings.ReplaceAll(strings.Replace(raw, line, updated, 1), `"true"`, `"retry"`)
			_, err := Compile([]byte(renamed), Registry{})
			if (err == nil) != (start == tc.byteStart) {
				t.Fatal(start, err)
			}
			if err == nil {
				col := len(utf16.Encode([]rune(line[:start])))
				if col != tc.utfStart {
					t.Fatal(col)
				}
				t.Logf("CEL 1:13, JSON line 2 bytes [%d,%d) UTF-16 [%d,%d)", start, start+len(tc.label), col, col+len(tc.label))
			}
		}
	}
}
