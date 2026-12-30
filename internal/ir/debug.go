package ir

// Inspection is opt-in for offline stepping. Live transitions retain only
// provenance so Temporal histories do not copy every intermediate value.
type Inspection struct {
	Bindings    map[string]any `json:"bindings,omitempty"`
	Evaluations []Evaluation   `json:"evaluations,omitempty"`
	Sent        *Value         `json:"sent,omitempty"`
}
type Evaluation struct {
	CEL    string `json:"cel"`
	Result any    `json:"result"`
	Cost   uint64 `json:"cost"`
}
