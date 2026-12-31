package ir

// Inspection captures decisions and expression details. Live events keep
// route reasons and provenance without copying intermediate values.
type Inspection struct {
	Decisions   []Decision     `json:"decisions,omitempty"`
	Exit        string         `json:"exit,omitempty"`
	Bindings    map[string]any `json:"bindings,omitempty"`
	Evaluations []Evaluation   `json:"evaluations,omitempty"`
	Sent        *Value         `json:"sent,omitempty"`
}
type Evaluation struct {
	CEL    string `json:"cel"`
	Result any    `json:"result"`
	Cost   uint64 `json:"cost"`
}
