package ir

import (
	"fmt"
	"math"
	"time"
)

// Effect describes the strongest capability used by an operation. It does
// not grant permission. The implementation still checks each attempt.
type Effect string

const (
	RecordEffect   Effect = "record"
	ExternalEffect Effect = "external"
	AgentEffect    Effect = "agent"
)

// The host supplies contracts. Graphs name an exact version. The spelling
// without an @ suffix always means v1, including on replay.
type Contract struct {
	Version          int
	Effect           Effect
	Types            Types
	LegacyTypes      Types
	ForkResult       Type
	Input, Output    Type
	InfraAttempts    int
	TimeoutSeconds   int
	HeartbeatSeconds int
}

type Registry struct{ activities map[string]Contract }

// Register runs during host assembly. Once shared, treat a registry and
// its schema declarations as immutable.
func (r *Registry) Register(name string, c Contract) (string, error) {
	if !ident.MatchString(name) || c.Version < 1 {
		return "", fmt.Errorf("invalid operation %q version %d", name, c.Version)
	}
	key := name
	if c.Version > 1 {
		key = fmt.Sprintf("%s@%d", name, c.Version)
	}
	if _, exists := r.activities[key]; exists {
		return "", fmt.Errorf("duplicate operation %s", key)
	}
	switch c.Effect {
	case RecordEffect, ExternalEffect, AgentEffect:
	default:
		return "", fmt.Errorf("%s: missing or unknown effect", key)
	}
	if c.InfraAttempts < 1 || c.InfraAttempts > math.MaxInt32 || c.TimeoutSeconds < 1 ||
		int64(c.TimeoutSeconds) > math.MaxInt64/int64(time.Second) ||
		c.HeartbeatSeconds < 0 || c.HeartbeatSeconds >= c.TimeoutSeconds {
		return "", fmt.Errorf("%s: invalid delivery limits", key)
	}
	schemas := []Types{c.Types}
	if c.LegacyTypes != nil {
		schemas = append(schemas, c.LegacyTypes)
	}
	for _, ts := range schemas {
		if err := ts.validate(); err != nil {
			return "", fmt.Errorf("%s: %w", key, err)
		}
		if !ts.port(c.Input) || !ts.port(c.Output) || c.ForkResult != "" && ts[string(c.ForkResult)].Record == nil {
			return "", fmt.Errorf("%s: invalid ports", key)
		}
	}
	if r.activities == nil {
		r.activities = make(map[string]Contract)
	}
	r.activities[key] = c
	return key, nil
}

func (r Registry) Lookup(key string) (Contract, bool) {
	c, ok := r.activities[key]
	return c, ok
}

// Result is shared by the Temporal adapter and registered operations.
type Result struct {
	Exit       string `json:"exit,omitempty"`
	Value      Value
	Superseded bool
}
