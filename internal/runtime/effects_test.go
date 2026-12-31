package runtime

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/identity"
)

func loadExample(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile("../../examples/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err = engine.Decode(b, v); err != nil {
		t.Fatal(err)
	}
}

func TestFactoryLoop(t *testing.T) {
	var d engine.Definition
	loadExample(t, "fix-loop", &d)
	p, err := engine.Compile(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		passAt    int
		end       string
		exhausted bool
	}{{2, "merge", false}, {9, "escalate", true}} {
		var v engine.Value
		loadExample(t, "change", &v)
		v.Data["reviewPassAt"] = test.passAt
		state, err := p.Start(v)
		if err != nil {
			t.Fatal(err)
		}
		var tags []string
		exhausted := false
		for {
			call, n, err := p.Current(state)
			if err != nil {
				t.Fatal(err)
			}
			if n.Kind == "end" || n.Kind == "approval" {
				if n.ID != test.end || exhausted != test.exhausted {
					t.Fatal(n.ID, exhausted)
				}
				break
			}
			out := call.Input
			if call.Exhausted {
				exhausted = true
			} else if n.Kind == "script" {
				if n.ID == "fix" {
					tags = append(tags, out.Tag)
				}
				out, err = script(n, call.Input)
				if err != nil {
					t.Fatal(err)
				}
			}
			if err = p.Advance(state, out); err != nil {
				t.Fatal(err)
			}
		}
		if !reflect.DeepEqual(tags, []string{"FailedCI", "ChangesRequested"}) {
			t.Fatal(tags)
		}
	}
}
func TestResearchPolicy(t *testing.T) {
	var d engine.Definition
	var v engine.Value
	loadExample(t, "research", &d)
	loadExample(t, "issue", &v)
	p, err := engine.Compile(d)
	if err != nil {
		t.Fatal(err)
	}
	state, err := p.Start(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range d.Nodes {
		if n.Kind != "policy" {
			continue
		}
		task := Task{Node: n, Call: engine.Invocation{Input: state.Input}}
		s := Store{}
		if _, err = s.Execute(context.Background(), task); err != nil {
			t.Fatal(err)
		}
		task.Call.Input.Data["repo"] = "outside"
		if _, err = s.Execute(context.Background(), task); err == nil {
			t.Fatal("allowed outside repository")
		}
		return
	}
	t.Fatal("missing policy")
}
func TestACPTurn(t *testing.T) {
	lines := `{"id":1,"result":{"protocolVersion":1}}
{"id":2,"result":{"sessionId":"A"}}
{"method":"session/request_permission","id":27,"params":{}}
{"method":"session/update","params":{"sessionId":"A","update":{"sessionUpdate":"agent_message_chunk","content":{"text":"first"}}}}
{"id":3,"result":{"stopReason":"end_turn"}}
{"method":"session/update","params":{"sessionId":"A","update":{"sessionUpdate":"agent_message_chunk","content":{"text":"second"}}}}
{"id":4,"result":{"stopReason":"end_turn"}}
`
	var sent bytes.Buffer
	var chunks []string
	result, err := acp(&sent, strings.NewReader(lines), "/test", "start", false, &identity.AgentIdentity{}, func(x string) { chunks = append(chunks, x) }, func() string {
		if len(chunks) == 1 {
			return "follow-up"
		}
		return ""
	})
	if err != nil || result != "firstsecond" || len(chunks) != 2 || !strings.Contains(sent.String(), "cancelled") || !strings.Contains(sent.String(), "follow-up") {
		t.Fatal(result, err, sent.String())
	}
}
