package review

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

// IssueAttempts bounds broker reads within a single FetchIssue activity.
const IssueAttempts = 3

// Each revision owns its patch, test evidence and votes. Never carry a green
// result or a review across a fix, even when a builder repeats the same file.
type Factory struct {
	References    bool    `json:"references,omitempty"`
	Number        int     `json:"number"`
	FetchAttempts int     `json:"fetchAttempts"`
	Body          string  `json:"body"`
	Rounds        []Round `json:"rounds"`
	Pending       string  `json:"pending,omitempty"`
}
type Round struct {
	AgentRun string           `json:"agentRun,omitempty"`
	Source   string           `json:"source"`
	Patch    string           `json:"patch"`
	Digest   string           `json:"digest"`
	Tests    string           `json:"tests"`
	Passed   bool             `json:"passed"`
	Votes    map[string]Reply `json:"votes,omitempty"`
}

func (f Factory) Latest() Round {
	if len(f.Rounds) == 0 {
		return Round{}
	}
	return f.Rounds[len(f.Rounds)-1]
}

type Evidence struct {
	Round
	Title, Body string
	Attempts    int
}
type FactoryRunner func(context.Context, Record) (Evidence, error)

func registerFactory(reg map[string]ir.Contract, panel ir.Types) {
	ts := ir.Types{
		"FactoryIssue": {Record: ir.Fields{"number": "int"}},
		"FactoryStage": {Enum: []string{"Loading", "Building", "Testing", "Judging", "Fixing", "Asking", "Finished", "Withdrawn", "Outdated"}},
		"FactoryState": {Record: ir.Fields{"stage": "FactoryStage", "seq": "int", "due": "int", "fetchAttempts": "int", "round": "int", "patch": "string", "digest": "string", "tests": "string", "passed": "bool", "ready": "bool"}},
		"Vote":         panel["Vote"], "Ballot": panel["Ballot"], "Decision": panel["Decision"],
	}
	legacy := maps.Clone(ts)
	fields := maps.Clone(ts["FactoryState"].Record)
	fields["patch"], fields["tests"] = "optional:artifact:string", "optional:artifact:string"
	ts["FactoryState"] = ir.Decl{Record: fields}
	for _, op := range []string{"ReadFactory", "FetchIssue", "BuildPatch", "FixPatch", "TestPatch", "ReviewPatch", "DecidePatch", "AskFactory"} {
		c := ir.Contract{Version: 1, Effect: ir.RecordEffect, LegacyTypes: legacy, Types: ts, Input: "FactoryState", Output: "FactoryState", InfraAttempts: 3, TimeoutSeconds: 10}
		switch op {
		case "ReadFactory":
			c.Input = "FactoryIssue"
		case "BuildPatch", "FixPatch", "ReviewPatch":
			c.InfraAttempts, c.TimeoutSeconds = 2, 300
			c.HeartbeatSeconds, c.Effect = 15, ir.AgentEffect
			if op == "ReviewPatch" {
				c.Output, c.ForkResult = "Vote", "Ballot"
			}
		case "FetchIssue", "TestPatch":
			c.InfraAttempts, c.TimeoutSeconds = 1, 30
			c.Effect = ir.ExternalEffect
		case "DecidePatch":
			c.Input = "Ballot"
		}
		reg[op] = c
	}
}

func newFactory(input ir.Value, provider string) (Record, error) {
	number, err := json.Marshal(input.Data["number"])
	if err != nil || string(number) != "1" || (provider != "factory-acp" && provider != "fixture") {
		return Record{}, fmt.Errorf("slugify factory requires test issue 1 and fixture or factory-acp")
	}
	return Record{
		View:   View{Stage: "Loading", Current: 1},
		Input:  Subject{Subject: "Developers can convert titles to ASCII slugs", Maker: "codex", Version: 1},
		Policy: "independent", Reviewer: "panel", Provider: provider,
		Factory: &Factory{Number: 1},
	}, nil
}

// EvidenceRef is the wire shape of artifact<string>. Only the host
// constructs storage keys. Empty fields are absent until their activity.
type EvidenceRef struct {
	ID        string `json:"id"`
	Digest    string `json:"digest"`
	Bytes     int    `json:"bytes"`
	MediaType string `json:"mediaType"`
	Schema    string `json:"schema"`
}

func EvidenceAddress(kind, body string) *EvidenceRef {
	if body == "" {
		return nil
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	media := "text/plain"
	if kind == "patch" {
		media = "text/x-diff"
	}
	return &EvidenceRef{ID: "evidence/" + kind + "/" + digest, Digest: digest, Bytes: len(body), MediaType: media, Schema: "factory." + kind + ".v1"}
}

func (r Record) factorySnapshot() ir.Value {
	a := r.Factory.Latest()
	var patch, tests any = a.Patch, a.Tests
	if r.Factory.References {
		patch, tests = EvidenceAddress("patch", a.Patch), EvidenceAddress("tests", a.Tests)
	}
	return ir.Value{Tag: "FactoryState", Data: map[string]any{
		"stage": r.Stage, "seq": r.Seq, "due": r.Due, "fetchAttempts": r.Factory.FetchAttempts,
		"round": len(r.Factory.Rounds), "patch": patch, "digest": a.Digest,
		"tests": tests, "passed": a.Passed, "ready": r.Counted,
	}}
}

func (r Record) CanRun(op string) bool {
	if r.Factory == nil || r.Current != r.Input.Version {
		return false
	}
	n := len(r.Factory.Rounds)
	switch op {
	case "FetchIssue":
		return n == 0 && r.Stage == "Loading"
	case "BuildPatch":
		return n == 0 && r.Stage == "Building"
	case "FixPatch":
		return n == 1 && r.Stage == "Fixing"
	case "TestPatch":
		return n > 0 && r.Stage == "Testing"
	}
	return false
}

// Both the graph visit cap and this host guard bound paid work. Waking a
// workflow resets the graph's counters, but cannot reset the number of patches.
func (r *Record) ApplyPatch(op string, a Evidence, cause error) error {
	if !r.CanRun(op) {
		return fmt.Errorf("cannot apply %s at %s", op, r.Stage)
	}
	f := r.Factory
	if op == "TestPatch" && cause == nil && (f.Latest().Digest != a.Digest || a.Tests == "") {
		return fmt.Errorf("test evidence does not match the candidate")
	}
	if (op == "BuildPatch" || op == "FixPatch") && cause == nil && (a.Patch == "" || a.Digest == "" || a.Source == "") {
		return fmt.Errorf("empty candidate")
	}
	f.Pending = ""
	if op == "FetchIssue" {
		f.FetchAttempts = a.Attempts
	}
	r.Seq++
	if cause != nil {
		r.Stage = "Asking"
		r.Note = op + " failed: " + cause.Error()
		return nil
	}
	if op == "FetchIssue" {
		r.Input.Subject = a.Title
		f.Body = a.Body
		r.Stage = "Building"
		return nil
	}
	if op == "TestPatch" {
		current := &f.Rounds[len(f.Rounds)-1]
		current.Passed, current.Tests = a.Passed, a.Tests
		r.Stage = "Judging"
		if !a.Passed {
			r.Stage = "Fixing"
			r.Note = "Acceptance tests failed."
		}
		return nil
	}
	f.Rounds = append(f.Rounds, Round{AgentRun: a.AgentRun, Patch: a.Patch, Source: a.Source, Digest: a.Digest})
	r.Votes = nil
	r.Stage = "Testing"
	r.Note = ""
	return nil
}

func (r *Record) decidePatch() error {
	f := r.Factory
	if !f.Latest().Passed {
		return fmt.Errorf("no passing test evidence")
	}
	f.Rounds[len(f.Rounds)-1].Votes = r.Votes
	r.Seq++
	claude, agy := r.Votes["claude"].Verdict, r.Votes["agy"].Verdict
	switch {
	case !valid(claude) || !valid(agy):
		r.Stage = "Asking"
		r.Note = "An independent review was unavailable."
	case claude == "approve" && agy == "approve":
		r.Stage = "Finished"
		r.Counted = true
		r.Verdict = "approve"
		r.Note = "Tests passed and both independent reviewers approved."
	default:
		r.Stage = "Fixing"
		r.Note = "Independent review requested changes."
	}
	return nil
}
func (r *Record) askFactory(now int64) error {
	if r.Factory == nil {
		return fmt.Errorf("expected factory")
	}
	if r.Stage == "Fixing" && len(r.Factory.Rounds) == 2 {
		r.Stage = "Asking"
		r.Note += " One repair already attempted."
	}
	if r.Stage != "Asking" {
		return fmt.Errorf("escalation not due")
	}
	r.Reviewer = "operator"
	return r.Apply("AskOperator", Reply{}, now)
}
func (r Record) factoryQuestion() string {
	a := r.Factory.Latest()
	var b strings.Builder
	fmt.Fprintf(&b, "Issue #%d · %s\n%s\nCandidate %s\n%s", r.Factory.Number, r.Input.Subject, r.Note, a.Digest, a.Tests)
	for _, seat := range seats {
		if v, ok := r.Votes[seat]; ok {
			fmt.Fprintf(&b, "\n%s · %s — %s", seat, v.Verdict, v.Note)
		}
	}
	return b.String() + "\nReply with next steps. Your answer closes this run without approving or merging the patch."
}
