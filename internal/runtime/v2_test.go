package runtime

import (
	"context"
	"fmt"
	"github.com/tbhb-dev/temporal-interpreter/internal/review"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tbhb-dev/temporal-interpreter/internal/ir"
	"github.com/tbhb-dev/temporal-interpreter/internal/question"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

func runV2Example(t *testing.T, name, input string, invoke func(context.Context, string, ir.Call) (question.Result, error)) ir.Value {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(Scoped)
	env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
	env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
	env.RegisterActivityWithOptions(invoke, activity.RegisterOptions{Name: "InvokeV2"})
	r := RunV2{ID: name}
	loadExample(t, name, &r.Definition)
	loadExample(t, input, &r.Input)
	env.ExecuteWorkflow(InterpretV2, r)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var result ir.Value
	if err := env.GetWorkflowResult(&result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestParallelActivitiesOverlap(t *testing.T) {
	// The CI activity cannot finish before review starts on each revision.
	// A serial scheduler would block here before it even dispatches review.
	review := make(chan int, 1)
	result := runV2Example(t, "parallel", "change", func(ctx context.Context, id string, c ir.Call) (question.Result, error) {
		switch c.ID {
		case "review":
			review <- c.Visit
		case "ci":
			select {
			case visit := <-review:
				if visit != c.Visit {
					return question.Result{}, fmt.Errorf("crossed visits")
				}
			case <-time.After(2 * time.Second):
				return question.Result{}, fmt.Errorf("review never started")
			}
		}
		return (&Store{}).InvokeV2(ctx, id, c)
	})
	if result.Tag != "Report" {
		t.Fatal(result)
	}
	for _, id := range []string{"ci", "review"} {
		data := result.Data[id].(map[string]any)
		if data["passed"] != true || data["revision"] != float64(2) {
			t.Fatal(result)
		}
	}
}

func TestQuestionWakesAfterReminder(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(Scoped)
	var r RunV2
	loadExample(t, "question", &r.Definition)
	loadExample(t, "ask", &r.Input)
	q, err := question.New(r.Input)
	if err != nil {
		t.Fatal(err)
	}
	env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
	env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
	env.RegisterActivityWithOptions(func(_ context.Context, _ string, c ir.Call) (question.Result, error) {
		now := env.Now().Unix()
		if err := q.Apply(c.Activity, now, "", ""); err != nil {
			return question.Result{}, err
		}
		return question.Result{Value: q.SnapshotAt(now)}, nil
	}, activity.RegisterOptions{Name: "InvokeV2"})
	env.RegisterDelayedCallback(func() {
		if err := q.Receive(question.Event{Kind: "drop", ID: "d"}); err != nil {
			t.Error(err)
		}
		env.SignalWorkflow("wake", true)
	}, 25*time.Hour)
	env.ExecuteWorkflow(InterpretV2, r)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	if q.Stage != "Withdrawn" || q.Reminders != 1 || q.Drop {
		t.Fatal(q)
	}
}

func TestScopedActivities(t *testing.T) {
	s := &Store{}
	winner := runV2Example(t, "contest", "change", s.InvokeV2)
	if winner.Tag != "Mirror" || (winner.Data["name"] != "east" && winner.Data["name"] != "west") {
		t.Fatal(winner)
	}
	result := runV2Example(t, "batch", "batch-input", s.InvokeV2)
	if result.Tag != "Decision" || result.Data["event"] != "timeout" {
		t.Fatal(result)
	}
}

func TestInterruptWhileSelecting(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(Scoped)
	env.RegisterActivityWithOptions(func(context.Context, string) (int, error) { return 0, nil }, activity.RegisterOptions{Name: "BeginV2"})
	env.RegisterActivityWithOptions(func(context.Context, Event) error { return nil }, activity.RegisterOptions{Name: "Record"})
	env.RegisterActivityWithOptions((&Store{}).InvokeV2, activity.RegisterOptions{Name: "InvokeV2"})
	r := RunV2{ID: "interrupt"}
	loadExample(t, "batch", &r.Definition)
	loadExample(t, "batch-input", &r.Input)
	env.RegisterDelayedCallback(func() { env.SignalWorkflow("interrupt", "withdraw") }, 10*time.Second)
	env.ExecuteWorkflow(InterpretV2, r)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	var result ir.Value
	if err := env.GetWorkflowResult(&result); err != nil || result.Data["event"] != "withdraw" {
		t.Fatal(err, result)
	}
}

func TestPanelVotesOverlap(t *testing.T) {
	var input ir.Value
	loadExample(t, "panel-input", &input)
	var started atomic.Int32
	all := make(chan struct{})
	result := runV2Example(t, "panel", "panel-input", func(ctx context.Context, _ string, c ir.Call) (question.Result, error) {
		r, err := review.New(input, "fixture")
		if err != nil {
			return question.Result{}, err
		}
		switch c.Activity {
		case "PanelVote":
			if started.Add(1) == 3 {
				close(all)
			}
			select {
			case <-all:
			case <-time.After(2 * time.Second):
				return question.Result{}, fmt.Errorf("votes did not overlap")
			}
			return question.Result{Value: ir.Value{Tag: "Vote", Data: map[string]any{"verdict": "approve", "note": c.ID}}}, nil
		case "TallyPanel":
			r.Votes, err = review.Ballot(c.Input)
			if err != nil {
				return question.Result{}, err
			}
			for _, seat := range []string{"codex", "claude", "agy"} {
				if r.Votes[seat].Note != seat {
					return question.Result{}, fmt.Errorf("wrong ballot")
				}
			}
			if err = r.Tally(c.Input); err != nil {
				return question.Result{}, err
			}
		case "ReadPanel":
		default:
			return question.Result{}, fmt.Errorf("unexpected activity %s", c.Activity)
		}
		return question.Result{Value: r.Snapshot()}, nil
	})
	if result.Data["counted"] != true || started.Load() != 3 {
		t.Fatal(result)
	}
}
