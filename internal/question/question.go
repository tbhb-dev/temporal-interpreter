// Package question is the first registered activity family. Only activities
// see authoritative records. The graph schedules work against a snapshot.
package question

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
)

type Ask struct {
	Subject  string `json:"subject"`
	Text     string `json:"text"`
	Assignee string `json:"assignee"`
	Launch   bool   `json:"launch"`
	Reserved bool   `json:"reserved"`
}
type Event struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Author  string `json:"author,omitempty"`
	Text    string `json:"text,omitempty"`
	Version int    `json:"version,omitempty"`
	Base    int    `json:"base,omitempty"`
	Agent   bool   `json:"agent,omitempty"`
	Present bool   `json:"present,omitempty"`
	Source  string `json:"source,omitempty"`
}
type Snapshot struct {
	Stage   string `json:"stage"`
	Seq     int    `json:"seq"`
	Version int    `json:"version"`
	Launch  bool   `json:"launch"`
	Drop    bool   `json:"drop"`
	Pending bool   `json:"pending"`
	Prior   string `json:"prior"`
	Reply   string `json:"reply"`
	Due     int64  `json:"due"`
	Now     int64  `json:"now"`
}
type Record struct {
	Snapshot
	Ask           Ask    `json:"ask"`
	Candidate     *Event `json:"candidate,omitempty"`
	Answer        string `json:"answer"`
	AnswerVersion int    `json:"answerVersion"`
	Sent          int64  `json:"sent"`
	Reminders     int    `json:"reminders"`
	Reason        string `json:"reason"`
	PriorID       string `json:"priorId"`
}

func Contracts() map[string]ir.Contract {
	types := ir.Types{
		"Ask":      {Record: ir.Fields{"subject": "string", "text": "string", "assignee": "string", "launch": "bool", "reserved": "bool"}},
		"Stage":    {Enum: []string{"Searching", "Found", "Offering", "Open", "Answered", "Withdrawn"}},
		"Snapshot": {Record: ir.Fields{"stage": "Stage", "seq": "int", "version": "int", "launch": "bool", "drop": "bool", "pending": "bool", "prior": "string", "reply": "string", "due": "int", "now": "int"}},
	}
	acts := map[string]ir.Contract{}
	for _, name := range []string{"ReadQuestion", "FindAnswers", "OfferAnswer", "SendQuestion", "AcceptAnswer", "Withdraw", "Remind"} {
		input := ir.Type("Snapshot")
		if name == "ReadQuestion" {
			input = "Ask"
		}
		acts[name] = ir.Contract{Version: 1, Effect: ir.RecordEffect, Types: types, Input: input, Output: "Snapshot", InfraAttempts: 3, TimeoutSeconds: 10}
	}
	return acts
}
func New(v ir.Value) (Record, error) {
	var a Ask
	b, err := json.Marshal(v.Data)
	if err != nil {
		return Record{}, err
	}
	if err = json.Unmarshal(b, &a); err != nil {
		return Record{}, err
	}
	if v.Tag != "Ask" || strings.TrimSpace(a.Subject) == "" || strings.TrimSpace(a.Text) == "" || strings.TrimSpace(a.Assignee) == "" {
		return Record{}, fmt.Errorf("expected question subject, text and assignee")
	}
	return Record{Ask: a, Snapshot: Snapshot{Stage: "Searching", Version: 1, Launch: a.Launch}}, nil
}

func (q *Record) Receive(e Event) error {
	if e.ID == "" || q.Stage == "Withdrawn" || q.Drop {
		return fmt.Errorf("missing delivery ID or question withdrawn")
	}
	if q.Stage == "Answered" && e.Kind != "answer" {
		return fmt.Errorf("only replacement answers are accepted")
	}
	switch e.Kind {
	case "answer":
		if q.Sent == 0 || strings.TrimSpace(e.Text) == "" || e.Base != q.AnswerVersion || q.Pending {
			return fmt.Errorf("question not sent, empty answer or stale answer version")
		}
		q.Pending = true
		q.Candidate = &e
	case "edit":
		q.Version++
		q.Reply = ""
		q.Prior = ""
		q.PriorID = ""
		q.Reason = "Subject changed. Review the latest version."
		if !q.Launch {
			q.Drop = true
		} else if q.Stage == "Offering" {
			q.Reply = "ask"
		}
	case "drop", "withdraw":
		q.Drop = true
	case "stop":
		q.Launch = false
	case "enough", "ask":
		if q.Stage != "Offering" || e.Version != q.Version || !q.Launch {
			return fmt.Errorf("offer no longer current")
		}
		q.Reply = e.Kind
	default:
		return fmt.Errorf("unknown question event %q", e.Kind)
	}
	q.Seq++
	return nil
}

func (q Record) reject() string {
	e := q.Candidate
	switch {
	case e == nil || e.Agent || e.Author != q.Ask.Assignee:
		return "Answer must come from the assigned person"
	case q.Ask.Reserved && (!e.Present || e.Source != "local"):
		return "Local presence required"
	case e.Version != q.Version:
		return "Subject version changed"
	case e.Base != q.AnswerVersion:
		return "Answer was replaced"
	}
	return ""
}

func (q Record) Final() bool { return !q.Pending && (q.Stage == "Answered" || q.Stage == "Withdrawn") }
func (q Record) SnapshotAt(now int64) ir.Value {
	x := q.Snapshot
	x.Now = now
	b, _ := json.Marshal(x)
	var data map[string]any
	if err := ir.Decode(b, &data); err != nil {
		panic(err)
	}
	return ir.Value{Tag: "Snapshot", Data: data}
}
func (q *Record) Apply(name string, now int64, priorID, prior string) error {
	switch name {
	case "ReadQuestion":
		return nil
	case "FindAnswers":
		if q.Stage != "Searching" {
			return fmt.Errorf("search already completed")
		}
		q.Stage = "Found"
		q.PriorID = priorID
		q.Prior = prior
	case "OfferAnswer":
		if q.Stage != "Found" || !q.Launch || q.Prior == "" {
			return fmt.Errorf("no live launch or prior answer")
		}
		q.Stage = "Offering"
		q.Due = now + 600
	case "SendQuestion":
		if q.Stage != "Found" && q.Stage != "Offering" {
			return fmt.Errorf("invalid send")
		}
		q.Stage = "Open"
		q.Sent = now
		q.Due = now + 86400
	case "Remind":
		if q.Stage != "Open" || now < q.Due {
			return fmt.Errorf("reminder not due")
		}
		q.Reminders++
		q.Due = now + 86400
	case "AcceptAnswer":
		if !q.Pending || q.Drop || q.Sent == 0 {
			return fmt.Errorf("no pending answer")
		}
		q.Reason = q.reject()
		if q.Reason == "" {
			q.Answer = q.Candidate.Text
			q.AnswerVersion++
			q.Stage = "Answered"
			q.Due = 0
		}
		q.Pending = false
		q.Candidate = nil
	case "Withdraw":
		if !q.Drop && !(q.Stage == "Offering" && q.Reply == "enough" && q.Launch) {
			return fmt.Errorf("no withdrawal reason")
		}
		q.Reason = "Waiting work ended or question withdrawn"
		if !q.Drop {
			q.Reason = "Earlier answer accepted: " + q.PriorID
		}
		q.Pending = false
		q.Candidate = nil
		q.Drop = false
		q.Stage = "Withdrawn"
		q.Due = 0
	default:
		return fmt.Errorf("unregistered operation %q", name)
	}
	q.Seq++
	return nil
}
