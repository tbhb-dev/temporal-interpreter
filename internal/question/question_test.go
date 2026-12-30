package question

import "testing"

func apply(t *testing.T, q *Record, name string, now int64) {
	t.Helper()
	if err := q.Apply(name, now, "earlier", "Try again"); err != nil {
		t.Fatal(err)
	}
}

func TestOfferAndWithdrawal(t *testing.T) {
	q := Record{Snapshot: Snapshot{Stage: "Searching", Version: 1, Launch: true}}
	apply(t, &q, "FindAnswers", 1)
	apply(t, &q, "OfferAnswer", 2)
	if q.Due != 602 || q.Final() {
		t.Fatal(q)
	}
	if err := q.Receive(Event{Kind: "enough", ID: "1", Version: 1}); err != nil {
		t.Fatal(err)
	}
	apply(t, &q, "Withdraw", 3)
	if !q.Final() || q.Sent != 0 || q.AnswerVersion != 0 || q.Reason != "Earlier answer accepted: earlier" {
		t.Fatal(q)
	}
	if err := q.Receive(Event{Kind: "ask", ID: "2", Version: 1}); err == nil {
		t.Fatal("reopened withdrawal")
	}
}

func TestOnlyCurrentHumanAnswersReplace(t *testing.T) {
	q := Record{Ask: Ask{Assignee: "tony", Reserved: true}, Snapshot: Snapshot{Stage: "Found", Version: 1, Launch: true}}
	apply(t, &q, "SendQuestion", 1)
	if err := q.Apply("Remind", 86400, "", ""); err == nil {
		t.Fatal("early reminder")
	}
	apply(t, &q, "Remind", 86401)
	if q.Reminders != 1 || q.Due != 172801 || q.Final() {
		t.Fatal(q)
	}
	answer := Event{ID: "a", Kind: "answer", Text: "yes", Author: "tony", Version: 1, Source: "local", Present: true}
	for _, change := range []func(*Event){
		func(e *Event) { e.Agent = true },
		func(e *Event) { e.Source = "forge" },
		func(e *Event) { e.Present = false },
		func(e *Event) { e.Author = "other" },
	} {
		e := answer
		change(&e)
		if err := q.Receive(e); err != nil {
			t.Fatal(err)
		}
		apply(t, &q, "AcceptAnswer", 86402)
		if q.Final() || q.Answer != "" || q.Reason == "" || q.Pending {
			t.Fatal(q)
		}
	}
	if err := q.Receive(answer); err != nil {
		t.Fatal(err)
	}
	if err := q.Receive(Event{ID: "edit", Kind: "edit"}); err != nil {
		t.Fatal(err)
	}
	apply(t, &q, "AcceptAnswer", 86403)
	if q.Reason != "Subject version changed" || q.AnswerVersion != 0 {
		t.Fatal(q)
	}
	answer.Version = 2
	if err := q.Receive(answer); err != nil {
		t.Fatal(err)
	}
	apply(t, &q, "AcceptAnswer", 86404)
	if !q.Final() || q.AnswerVersion != 1 || q.Answer != "yes" {
		t.Fatal(q)
	}
	answer.Text = "no"
	answer.ID = "b"
	if err := q.Receive(answer); err == nil {
		t.Fatal("stale replacement")
	}
	answer.Base = 1
	if err := q.Receive(answer); err != nil || q.Final() {
		t.Fatal(err, q)
	}
	apply(t, &q, "AcceptAnswer", 86405)
	if !q.Final() || q.AnswerVersion != 2 || q.Answer != "no" {
		t.Fatal(q)
	}
}
