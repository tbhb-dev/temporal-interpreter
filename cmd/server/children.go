package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tbhb-dev/temporal-interpreter/internal/hierarchy"
	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// Resolve by digest only. The resulting parent travels intact through the
// revision store, Temporal, exports and offline verification.
func (s *server) pin(ctx context.Context, raw json.RawMessage) (json.RawMessage, error) {
	var g ir.Graph
	if err := ir.Decode(raw, &g); err != nil {
		return nil, err
	}
	refs := g.References()
	if len(refs) == 0 {
		return raw, nil
	}
	if len(refs) > 16 {
		return nil, fmt.Errorf("too many child revisions")
	}
	if g.Library == nil {
		g.Library = map[string]json.RawMessage{}
	}
	for _, id := range refs {
		if _, ok := g.Library[id]; ok {
			continue
		}
		var definition []byte
		if len(id) != 64 || s.Store == nil {
			return nil, fmt.Errorf("expected stored child revision %q", id)
		}
		if err := s.DB.QueryRowContext(ctx, "SELECT definition FROM revisions WHERE id=$1", id).Scan(&definition); err != nil {
			return nil, fmt.Errorf("cannot resolve child revision %s: %w", id, err)
		}
		g.Library[id] = definition
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	obj["library"], _ = json.Marshal(g.Library)
	b, err := json.Marshal(obj)
	if len(b) > 224<<10 {
		return nil, fmt.Errorf("pinned hierarchy exceeds 224 KiB")
	}
	return b, err
}

const partitionQuery = `SELECT coalesce(json_agg(record ORDER BY path),'[]') FROM partitions WHERE run_id=$1 AND step=$2`

// An entry partition can be sized before a run exists. Later invocations
// depend on upstream outputs and get the same check at dispatch.
func checkStart(p *ir.Program, input ir.Value, id string) error {
	state, err := p.Start(input, id, 0)
	if err != nil {
		return err
	}
	c, err := p.Current(state)
	if err != nil {
		return err
	}
	if c.Kind == "mapreduce" || c.Kind == "call" {
		_, err = hierarchy.Plan(p, c, id)
	}
	return err
}
