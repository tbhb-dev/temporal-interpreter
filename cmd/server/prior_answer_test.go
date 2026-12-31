package main

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
)

func TestPriorAnswer(t *testing.T) {
	for _, tc := range []struct {
		action, selected string
	}{
		{"unchanged", "new"}, {"read", "old"}, {"replay", "new"}, {"invalid", "old"},
		{"pending", "old"}, {"replace-before", "new"}, {"replace-after", "new"}, {"round-trip", "new"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			l := newLab(t)
			get := func(id string) question.Record {
				t.Helper()
				var raw []byte
				var q question.Record
				if err := l.DB.QueryRowContext(l.ctx, "SELECT state FROM questions WHERE run_id=$1", id).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(raw, &q); err != nil {
					t.Fatal(err)
				}
				return q
			}
			apply := func(id, name, token string) {
				t.Helper()
				c := ir.Call{Activity: name, Token: token}
				c.Input = ir.Value{Data: map[string]any{"seq": get(id).Seq}}
				if r, err := question.Execute(l.ctx, l.DB, id, c); err != nil || r.Superseded {
					t.Fatal(name, r, err)
				}
			}
			submit := func(id string, e question.Event) {
				t.Helper()
				if ok, err := question.Submit(l.ctx, l.DB, id, e); err != nil || !ok {
					t.Fatal(e, err)
				}
			}
			answer := func(id, text string, present bool) {
				base := get(id).AnswerVersion
				submit(id, question.Event{ID: fmt.Sprint(base), Kind: "answer", Base: base, Version: 1, Author: "operator", Text: text, Source: "local", Present: present})
				apply(id, "AcceptAnswer", fmt.Sprint(base))
			}
			for _, id := range []string{"old", "new"} {
				openQuestion(t, l.ctx, l.server, id)
				apply(id, "FindAnswers", "find")
				apply(id, "SendQuestion", "send")
				answer(id, id, true)
			}
			// Fix relative ages without relying on clock resolution.
			l.exec("UPDATE questions SET updated=now()-CASE run_id WHEN 'old' THEN interval '2 hours' ELSE interval '1 hour' END")
			switch tc.action {
			case "read":
				apply("old", "ReadQuestion", "refresh")
			case "replay":
				apply("old", "AcceptAnswer", "0")
			case "invalid":
				answer("old", "invalid", false)
			case "pending":
				submit("new", question.Event{ID: "1", Kind: "answer", Base: 1, Version: 1, Author: "operator", Text: "pending", Source: "local", Present: true})
			}
			openQuestion(t, l.ctx, l.server, "target")
			l.exec(`UPDATE runs SET input=jsonb_set(input,'{data,launch}','true') WHERE id='target';
 UPDATE questions SET state=jsonb_set(state,'{ask,launch}','true')||'{"launch":true}'::jsonb WHERE run_id='target'`)
			apply("target", "FindAnswers", "find")
			offer := get("target")
			if offer.PriorID != tc.selected || offer.Prior != tc.selected {
				t.Fatal(offer)
			}
			if tc.action == "replace-before" {
				answer("new", "revised", true)
			}
			apply("target", "OfferAnswer", "offer")
			submit("target", question.Event{ID: "accept", Kind: "enough", Version: 1})
			if tc.action == "replace-after" || tc.action == "round-trip" {
				answer("new", "revised", true)
			}
			if tc.action == "round-trip" {
				answer("new", "new", true)
			}
			apply("target", "Withdraw", "withdraw")
			final, source := get("target"), get(tc.selected)
			if final.Stage != "Withdrawn" || final.Prior != offer.Prior || final.AnswerVersion != 0 || final.PriorID != offer.PriorID {
				t.Fatal(final)
			}
			changed := tc.action == "replace-before" || tc.action == "replace-after"
			if (source.Answer != final.Prior) != changed || (source.AnswerVersion != 1) != (changed || tc.action == "round-trip") {
				t.Fatal(source, final)
			}
			t.Logf("offered %s, source now %s v%d", final.Prior, source.Answer, source.AnswerVersion)
		})
	}
}
