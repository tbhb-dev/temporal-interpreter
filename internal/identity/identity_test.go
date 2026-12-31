package identity

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTrailer(t *testing.T) {
	id := Start("codex-acp")
	id.StartedAt = time.Date(2026, 12, 30, 20, 15, 0, 0, time.UTC)
	id.Open("abc", "2.18.0", []Option{{ID: "model", CurrentValue: "gpt-6.3-astra"}, {Category: "thought_level", CurrentValue: "low"}})
	want := "Generated-by: LLM effort=low;harness=codex;model=openai:gpt-6.3-astra;run=" + id.Run + ";session=sha-256-64:ba7816bf8f01cfea;started_at=2026-12-30T20:15:00Z;surface=acp"
	if id.Trailer() != want {
		t.Fatal(id.Trailer())
	}
	for _, field := range []string{"gpt-6;session=injected", "gpt-6\nGenerated-by: LLM", "default", ""} {
		bad := Start("codex-acp")
		bad.Open("private-session", "2.1\n", []Option{{ID: "model", CurrentValue: field}})
		raw, _ := json.Marshal(bad)
		if bad.Trailer() != "" || bad.AdapterVersion != "" || strings.Contains(string(raw), "private-session") {
			t.Fatal(string(raw))
		}
	}
}

func TestIndependent(t *testing.T) {
	builder, claude, agy := Start("codex-acp"), Start("claude-acp"), Start("agy-acp")
	builder.Open("b", "", []Option{{ID: "model", CurrentValue: "gpt-6"}})
	claude.Open("c", "", []Option{{ID: "model", CurrentValue: "default"}})
	agy.Open("a", "", []Option{{ID: "model", CurrentValue: "gemini-4-neon"}})
	ambiguous := claude
	ambiguous.Complete([]Usage{{"claude-one"}, {"claude-two"}})
	if ambiguous.Trailer() != "" || Independent(builder, ambiguous, agy) {
		t.Fatal("ambiguous usage")
	}
	claude.Complete([]Usage{{"claude-one"}})
	if !Independent(builder, claude, agy) {
		t.Fatal("rejected distinct agents")
	}
	for _, change := range []func(*AgentIdentity){
		func(a *AgentIdentity) { a.Configure([]Option{{ID: "model", CurrentValue: "gemini-two"}}) },
		func(a *AgentIdentity) { a.Session = builder.Session },
		func(a *AgentIdentity) { a.Run = builder.Run },
		func(a *AgentIdentity) { a.Model = claude.Model },
		func(a *AgentIdentity) { a.Harness = "fixture" },
		func(a *AgentIdentity) { a.Effort = "max;session=bad" },
	} {
		bad := agy
		change(&bad)
		if Independent(builder, claude, bad) {
			t.Fatal("accepted", bad)
		}
	}
}
