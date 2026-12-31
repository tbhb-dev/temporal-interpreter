package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"testing"

	cedar "github.com/cedar-policy/cedar-go"
	"github.com/tbhb-dev/temporal-interpreter/internal/engine"
	"github.com/tbhb-dev/temporal-interpreter/internal/policy"
)

// The only tool in this fixture records a request for research. No native
// tools, remote services or model credentials are available to the proposal.
type toolFacts struct {
	Intent, Evidence, Policy string
}

func TestToolTurn(t *testing.T) {
	l := newLab(t)
	l.exec("CREATE TABLE turns(id text PRIMARY KEY, proposal text, facts jsonb, rule text, status text, approval text)")
	l.exec("CREATE TABLE grants(id text PRIMARY KEY, live boolean)")
	l.exec("CREATE TABLE destination(id text PRIMARY KEY, binding text, result text)")
	const permit = `permit(principal == Workflow::"local", action == Action::"research", resource == Repository::"org/repo");`
	const request = `{"tag":"ToolRequest","data":{"tool":"Research","repo":"org/repo"}}`
	const denied = `{"tag":"ToolRequest","data":{"tool":"Research","repo":"other/repo"}}`
	registry := engine.Definition{Types: map[string]engine.Record{
		"Final":       {"text": "string"},
		"ToolRequest": {"tool": "string", "repo": "string"},
	}}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	encode := func(v any) []byte { b, err := json.Marshal(v); must(err); return b }
	digest := func(v any) string { return fmt.Sprintf("%x", sha256.Sum256(encode(v))) }
	evaluate := func(raw string, f toolFacts) (string, string) {
		var v engine.Value
		if engine.Decode([]byte(raw), &v) != nil || registry.Check(v, []string{"Final", "ToolRequest"}) != nil {
			return "invalid", ""
		}
		if v.Tag == "Final" {
			return "final", ""
		}
		if v.Data["tool"] != "Research" {
			return "invalid", ""
		}
		set, err := cedar.NewPolicySetFromBytes("host", []byte(f.Policy))
		must(err)
		decision, diag := policy.Research(set, v.Data["repo"].(string))
		if decision != cedar.Allow || len(diag.Errors) > 0 {
			return "denied", ""
		}
		return "proposed", string(diag.Reasons[0].PolicyID)
	}
	for _, test := range []struct {
		name, raw, want string
		effects         int
	}{
		{"final", `{"tag":"Final","data":{"text":"done"}}`, "final", 0},
		{"unknown", `{"tag":"ToolRequest","data":{"tool":"Other","repo":"org/repo"}}`, "invalid", 0},
		{"wrong-type", `{"tag":"ToolRequest","data":{"tool":"Research","repo":1}}`, "invalid", 0},
		{"self-approve", `{"tag":"ToolRequest","data":{"tool":"Research","repo":"org/repo","approved":true}}`, "invalid", 0},
		{"no-graph-policy", denied, "denied", 0},
		{"no-approval", request, "pending", 0},
		{"intent", request, "stale", 0},
		{"evidence", request, "stale", 0},
		{"revision", request, "stale", 0},
		{"revoked", request, "denied", 0},
		{"live-destination", request, "done", 1},
		{"late-host", request, "done", 1},
		{"late-destination", request, "denied", 0},
		{"duplicate", request, "done", 1},
		{"lost", request, "done", 1},
		{"lost-then-revoked", request, "retired", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := test.name
			facts := toolFacts{"plan-1", digest("patch A"), permit}
			status, rule := evaluate(test.raw, facts)
			l.exec("INSERT INTO turns VALUES($1,$2,$3,$4,$5,NULL)", id, test.raw, encode(facts), rule, status)
			binding := func(raw string, f toolFacts, rule string) string { return digest([]any{id, raw, f, rule}) }
			if status == "proposed" && id != "no-approval" {
				l.exec("UPDATE turns SET approval=$2 WHERE id=$1", id, binding(test.raw, facts, rule))
			}
			l.exec("INSERT INTO grants VALUES($1,true)", id)
			current := facts
			switch id {
			case "intent":
				current.Intent = "plan-2"
			case "evidence":
				current.Evidence = digest("patch B")
			case "revision":
				current.Policy = permit + "\n"
			case "revoked":
				current.Policy = "forbid(principal,action,resource);"
			}
			// Read only durable state on each entry. The destination receipt lives
			// outside the turn transaction and survives a missing local result.
			dispatch := func(drop bool) (out string) {
				var raw, prior, rule, approval string
				var saved []byte
				must(l.DB.QueryRowContext(l.ctx, "SELECT proposal,facts,rule,status,coalesce(approval,'') FROM turns WHERE id=$1", id).Scan(&raw, &saved, &rule, &prior, &approval))
				if prior != "proposed" {
					return prior
				}
				if approval == "" {
					return "pending"
				}
				defer func() {
					if out != "uncertain" {
						l.exec("UPDATE turns SET status=$2 WHERE id=$1", id, out)
					}
				}()
				var original toolFacts
				must(json.Unmarshal(saved, &original))
				if approval != binding(raw, original, rule) {
					return "conflict"
				}
				decision, nowRule := evaluate(raw, current)
				var receipt string
				must(l.DB.QueryRowContext(l.ctx, "SELECT coalesce((SELECT binding FROM destination WHERE id=$1),'')", id).Scan(&receipt))
				if receipt != "" && receipt != approval {
					return "conflict"
				}
				if decision != "proposed" || approval != binding(raw, current, nowRule) {
					if receipt != "" {
						return "retired"
					}
					if decision != "proposed" {
						return decision
					}
					return "stale"
				}
				if receipt == "" {
					var live bool
					must(l.DB.QueryRowContext(l.ctx, "SELECT live FROM grants WHERE id=$1", id).Scan(&live))
					if !live {
						return "denied"
					}
					if id == "late-host" || id == "late-destination" {
						l.exec("UPDATE grants SET live=false WHERE id=$1", id)
					}
					if id == "late-destination" || id == "live-destination" {
						// Serialize with the revoker on the same destination row.
						result, err := l.DB.ExecContext(l.ctx, `WITH grant_row AS (SELECT id FROM grants WHERE id=$1 AND live FOR UPDATE)
 INSERT INTO destination SELECT id,$2,'done' FROM grant_row`, id, approval)
						must(err)
						n, err := result.RowsAffected()
						must(err)
						if n == 0 {
							return "denied"
						}
					} else {
						l.exec("INSERT INTO destination VALUES($1,$2,'done')", id, approval)
					}
					if drop {
						return "uncertain"
					}
				}
				var result string
				must(l.DB.QueryRowContext(l.ctx, "SELECT result FROM destination WHERE id=$1 AND binding=$2", id, approval).Scan(&result))
				return result
			}
			if id == "lost" || id == "lost-then-revoked" {
				if got := dispatch(true); got != "uncertain" {
					t.Fatal(got)
				}
				if id == "lost-then-revoked" {
					current.Policy = "forbid(principal,action,resource);"
				}
			}
			for range 2 {
				if got := dispatch(false); got != test.want {
					t.Fatal(got, test.want)
				}
			}
			var count int
			must(l.DB.QueryRowContext(l.ctx, "SELECT count(*) FROM destination WHERE id=$1", id).Scan(&count))
			if count != test.effects {
				t.Fatal(count)
			}
			t.Logf("result=%s effects=%d", test.want, count)
		})
	}
}
