// Package identity attributes a launch to its host-selected ACP harness.
// Adapter metadata is evidence about the session, never a model's own prose.
package identity

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

type AgentIdentity struct {
	Ambiguous      bool      `json:"ambiguous,omitempty"`
	Run            string    `json:"run"`
	Session        string    `json:"session"`
	Harness        string    `json:"harness"`
	AdapterVersion string    `json:"adapterVersion,omitempty"`
	Model          string    `json:"model,omitempty"`
	Effort         string    `json:"effort,omitempty"`
	StartedAt      time.Time `json:"startedAt"`
}

func hash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("sha-256-64:%x", sum[:8])
}

// A launch is one host invocation. Concurrent panel seats share a workflow
// ID but must never share a launch ID. Generate this only inside activities.
func Start(provider string) AgentIdentity {
	harness := map[string]string{"codex-acp": "codex", "claude-acp": "claude-code", "agy-acp": "antigravity", "local-acp": "fixture"}[provider]
	return AgentIdentity{Run: hash(uuid.NewString()), Harness: harness, StartedAt: time.Now().UTC().Truncate(time.Second)}
}

var token = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var digest = regexp.MustCompile(`^sha-256-64:[0-9a-f]{16}$`)
var effort = regexp.MustCompile(`^(none|minimal|low|medium|high|xhigh|max)$`)

// Only select options carry string values. Toggle options carry bools.
type Option struct {
	ID, Category string
	CurrentValue any
}

func (a *AgentIdentity) Open(session, version string, options []Option) {
	if session != "" {
		a.Session = hash(session)
	}
	if token.MatchString(version) {
		a.AdapterVersion = version
	}
	a.Configure(options)
}

// A single launch has one trailer. Do not credit all of its output to
// the last model if the adapter switches models part way through.
func (a *AgentIdentity) Configure(options []Option) {
	for _, o := range options {
		v, _ := o.CurrentValue.(string)
		switch {
		case o.ID == "model":
			a.observeModel(qualified(v))
		case o.Category == "thought_level" && effort.MatchString(v):
			a.Effort = v
		}
	}
}

func (a *AgentIdentity) observeModel(model string) {
	if a.Ambiguous {
		return
	}
	if a.Model != "" && a.Model != model {
		a.Ambiguous = true
		a.Model = ""
		return
	}
	a.Model = model
}

func qualified(model string) string {
	if !token.MatchString(model) {
		return ""
	}
	switch {
	case strings.HasPrefix(model, "gpt-"), strings.HasPrefix(model, "codex-"):
		return "openai:" + model
	case strings.HasPrefix(model, "claude-"):
		return "anthropic:" + model
	case strings.HasPrefix(model, "gemini-"):
		return "google:" + model
	}
	return ""
}

type Usage struct{ Model string }

// Claude can report "default" until the turn ends. Its usage also includes
// internal calls, so never pick a winner from several different models.
func (a *AgentIdentity) Complete(usage []Usage) {
	if a.Harness != "claude-code" || len(usage) == 0 {
		return
	}
	if len(usage) > 1 {
		a.Ambiguous = true
		a.Model = ""
		return
	}
	a.observeModel(qualified(usage[0].Model))
}

func (a AgentIdentity) Provider() string {
	provider, model, ok := strings.Cut(a.Model, ":")
	if !ok || qualified(model) != a.Model {
		return ""
	}
	return provider
}

// Trailer returns no attribution for fixtures, incomplete observations or
// invalid persisted values. An adapter release isn't a native CLI version.
func (a AgentIdentity) Trailer() string {
	if a.Ambiguous || !digest.MatchString(a.Run) || !digest.MatchString(a.Session) || a.StartedAt.IsZero() || a.Provider() == "" {
		return ""
	}
	switch a.Harness {
	case "codex", "claude-code", "antigravity":
	default:
		return ""
	}
	prefix := ""
	if a.Effort != "" {
		if !effort.MatchString(a.Effort) {
			return ""
		}
		prefix = "effort=" + a.Effort + ";"
	}
	return fmt.Sprintf("Generated-by: LLM %sharness=%s;model=%s;run=%s;session=%s;started_at=%s;surface=acp", prefix, a.Harness, a.Model, a.Run, a.Session, a.StartedAt.UTC().Format(time.RFC3339))
}

// The live publication gate counts independent providers as well as
// independent launches. Two harnesses can run the same provider's model.
func Independent(ids ...AgentIdentity) bool {
	for i, a := range ids {
		if a.Trailer() == "" {
			return false
		}
		for _, b := range ids[:i] {
			if a.Run == b.Run || a.Session == b.Session || a.Provider() == b.Provider() {
				return false
			}
		}
	}
	return true
}
