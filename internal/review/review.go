// Package review owns version eligibility independently of graph routing.
package review

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

type Subject struct {
	Subject string `json:"subject"`
	Version int    `json:"version"`
	Maker   string `json:"maker"`
}
type View struct {
	Stage    string `json:"stage"`
	Seq      int    `json:"seq"`
	Current  int    `json:"current"`
	Verdict  string `json:"verdict"`
	Counted  bool   `json:"counted"`
	Failures int    `json:"failures"`
	Due      int64  `json:"due"`
}
type Record struct {
	PendingJudge string           `json:"pendingJudge,omitempty"`
	AgentRun     string           `json:"agentRun,omitempty"`
	Factory      *Factory         `json:"factory,omitempty"`
	Policy       string           `json:"policy,omitempty"`
	Votes        map[string]Reply `json:"votes,omitempty"`
	View
	Input    Subject `json:"input"`
	Provider string  `json:"provider"`
	Reviewer string  `json:"reviewer"`
	Question string  `json:"question,omitempty"`
	Note     string  `json:"note,omitempty"`
	Head     string  `json:"head,omitempty"`
}
type Change struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}
type Reply struct {
	AgentRun string `json:"agentRun,omitempty"`
	Verdict  string `json:"verdict"`
	Note     string `json:"note"`
}

// Registry supplies the same declarations to the offline verifier.
func Registry() ir.Registry {
	var r ir.Registry
	for _, family := range []map[string]ir.Contract{question.Contracts(), Contracts()} {
		for name, c := range family {
			if _, err := r.Register(name, c); err != nil {
				panic(err)
			}
		}
	}
	return r
}

func Contracts() map[string]ir.Contract {
	r := map[string]ir.Contract{}
	types := ir.Types{
		"Subject":     {Record: ir.Fields{"subject": "string", "version": "int", "maker": "string"}},
		"Review":      {Record: ir.Fields{"stage": "ReviewStage", "seq": "int", "current": "int", "verdict": "string", "counted": "bool", "failures": "int", "due": "int"}},
		"ReviewStage": {Enum: []string{"Choosing", "Judging", "Checking", "Asking", "Finished", "Outdated", "Withdrawn"}},
	}
	for _, name := range []string{"ReadReview", "ChooseReviewer", "Judge", "CheckVerdict", "AskOperator"} {
		c := ir.Contract{Version: 1, Effect: ir.RecordEffect, Input: "Review", Output: "Review", InfraAttempts: 3, TimeoutSeconds: 10, Types: types}
		if name == "ReadReview" {
			c.Input = "Subject"
		}
		if name == "Judge" {
			// A second delivery can only recover a receipt or escalate a reserved turn.
			c.InfraAttempts = 2
			c.TimeoutSeconds = 300
			c.HeartbeatSeconds = 15
			c.Effect = ir.AgentEffect
		}
		r[name] = c
	}
	registerPanel(r, types)
	return r
}

func New(v ir.Value, provider string) (Record, error) {
	if v.Tag == "FactoryIssue" {
		return newFactory(v, provider)
	}
	var a Subject
	b, err := json.Marshal(v.Data)
	if err != nil {
		return Record{}, err
	}
	if err = json.Unmarshal(b, &a); err != nil {
		return Record{}, err
	}
	a.Maker = strings.ToLower(strings.TrimSpace(a.Maker))
	if (v.Tag != "Subject" && v.Tag != "PanelSubject") || a.Version < 1 || strings.TrimSpace(a.Subject) == "" || a.Maker == "operator" {
		return Record{}, fmt.Errorf("expected a versioned subject with an independent operator")
	}
	if v.Tag == "PanelSubject" {
		policy, _ := v.Data["policy"].(string)
		if (policy != "unanimous" && policy != "majority") || (provider != "fixture" && provider != "panel-acp") {
			return Record{}, fmt.Errorf("expected panel policy and fixture or panel-acp")
		}
		return Record{View: View{Stage: "Judging", Current: a.Version}, Input: a, Provider: provider, Reviewer: "panel", Policy: policy}, nil
	}
	switch provider {
	case "fixture", "local-acp", "codex-acp", "claude-acp", "agy-acp":
	default:
		return Record{}, fmt.Errorf("expected a review fixture or ACP provider")
	}
	return Record{View: View{Stage: "Choosing", Current: a.Version}, Input: a, Provider: provider}, nil
}
func (r Record) Snapshot() ir.Value {
	if r.Factory != nil {
		return r.factorySnapshot()
	}
	b, _ := json.Marshal(r.View)
	var data map[string]any
	if err := ir.Decode(b, &data); err != nil {
		panic(err)
	}
	return ir.Value{Tag: "Review", Data: data}
}
func (r Record) Final() bool {
	return r.Stage == "Outdated" || r.Stage == "Finished" || r.Stage == "Withdrawn"
}

func (r *Record) Advance(version int) error {
	if version <= r.Current || version > 9007199254740991 || r.Final() {
		return fmt.Errorf("expected a newer version on an open review")
	}
	r.Current = version
	r.Counted = false
	r.Stage = "Outdated"
	r.Seq++
	return nil
}
func (r Record) independent(who string) bool {
	return who != "" && r.Input.Maker != "" && who != strings.TrimSuffix(r.Input.Maker, "-acp")
}
func valid(v string) bool { return v == "approve" || v == "changes" }

// The only late write is an audit result for the one outstanding judge.
// No activity can turn it back into a verdict on a newer subject.
func (r *Record) Apply(op string, reply Reply, now int64) error {
	switch op {
	case "ReadFactory", "ReadReview", "ReadPanel":
		return nil
	case "ChooseReviewer":
		if r.Stage != "Choosing" {
			return fmt.Errorf("not choosing")
		}
		r.Reviewer = strings.TrimSuffix(r.Provider, "-acp")
		if r.Failures >= 3 || r.Failures > 0 && r.Provider != "fixture" || !r.independent(r.Reviewer) {
			r.Reviewer = "operator"
			r.Stage = "Asking"
		} else {
			r.Stage = "Judging"
		}
	case "Judge":
		if r.Policy != "" {
			return fmt.Errorf("expected panel votes")
		}
		if r.Stage != "Judging" && r.Stage != "Outdated" {
			return fmt.Errorf("no judge pending")
		}
		r.AgentRun = reply.AgentRun
		r.Verdict = reply.Verdict
		r.Note = reply.Note
		if r.Stage != "Outdated" {
			r.Stage = "Checking"
		}
	case "CheckVerdict":
		if r.Stage != "Checking" || r.Current != r.Input.Version {
			return fmt.Errorf("verdict is no longer current")
		}
		if valid(r.Verdict) && r.independent(r.Reviewer) {
			r.Counted = true
			r.Stage = "Finished"
		} else {
			r.Failures++
			r.Stage = "Choosing"
		}
	case "AskFactory":
		return r.askFactory(now)
	case "AskOperator":
		if r.Stage != "Asking" {
			return fmt.Errorf("not asking")
		}
		r.Due = now + 86400
	default:
		return fmt.Errorf("unknown review operation")
	}
	r.Seq++
	return nil
}

func (r *Record) Answer(answer string, withdrawn bool) error {
	if r.Stage != "Asking" {
		return fmt.Errorf("no question pending")
	}
	if withdrawn {
		r.Stage = "Withdrawn"
	} else if r.Factory != nil {
		if strings.TrimSpace(answer) == "" {
			return fmt.Errorf("missing next steps")
		}
		r.Stage = "Finished"
		r.Note = "Operator guidance: " + answer
	} else {
		r.Verdict = strings.ToLower(strings.TrimSpace(answer))
		r.Note = "Operator answer"
		if valid(r.Verdict) && r.Input.Maker != "operator" && r.Current == r.Input.Version {
			r.Stage = "Finished"
			r.Counted = true
		}
	}
	r.Seq++
	return nil
}
