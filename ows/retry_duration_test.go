package ows

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// Fixture scope: a single lookup, zero delay, both limits in whole seconds.
// The clock starts after the initial failure. No boundary ties in the script.
func (m *machine) timedRetry(handler object, started time.Time, body func() (any, object)) (any, object) {
	a, ok := field(handler, "retry.limit.attempt.duration.seconds")
	if !ok {
		return body()
	}
	d, ok := field(handler, "retry.limit.duration.seconds")
	if !ok {
		return nil, fault("configuration", 400, "fixture needs both duration limits in seconds")
	}
	elapsed := workflow.Now(m.ctx).Sub(started)
	attempt := time.Duration(a.(float64)) * time.Second
	if m.sharedRetryWindow {
		attempt -= elapsed
	}
	left := min(attempt, time.Duration(d.(float64))*time.Second-elapsed)
	parent := m.ctx
	ctx, cancel := workflow.WithCancel(parent)
	m.ctx = ctx
	defer func() { cancel(); m.ctx = parent }()
	expired := false
	workflow.Go(ctx, func(c workflow.Context) {
		if workflow.Sleep(c, left) == nil {
			expired = true
			cancel()
		}
	})
	out, err := body()
	if expired {
		return nil, fault("timeout", 408, "retry deadline")
	}
	return out, err
}

func TestRetryDuration(t *testing.T) {
	schema := releaseSchema(t)
	for _, tc := range []struct {
		name                          string
		shared                        bool
		attempt, total, finish, calls int
		success                       bool
	}{
		{"schema", false, 5, 20, 8, 3, true},
		{"reference", true, 5, 20, 5, 3, false},
		{"short-total", false, 5, 6, 6, 3, false},
		{"short-attempt", false, 3, 20, 3, 2, false},
		{"long-shared", true, 9, 20, 8, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := strings.Replace(retryDef, "          limit:\n            attempt:\n              count: 1", fmt.Sprintf(`          delay: {seconds: 0}
          limit:
            attempt:
              count: 3
              duration: {seconds: %d}
            duration: {seconds: %d}`, tc.attempt, tc.total), 1)
			def := decode(t, source).(object)
			if schema != nil {
				if err := schema.Validate(def); err != nil {
					t.Fatal(err)
				}
			}
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			fail := response{Fault: fault("communication", 503, "unavailable")}
			env.OnActivity(service, mock.Anything).Return(fail, nil).Once()
			env.OnActivity(service, mock.Anything).Return(fail, nil).After(4 * time.Second).Once()
			env.OnActivity(service, mock.Anything).Return(response{Value: "ok"}, nil).After(4 * time.Second).Maybe()
			start := env.Now()
			env.ExecuteWorkflow(interpret, request{Def: def, Input: object{"payload": object{"petId": 1}}, SharedRetryWindow: tc.shared})
			var r result
			if err := env.GetWorkflowResult(&r); err != nil {
				t.Fatal(err)
			}
			elapsed := env.Now().Sub(start)
			t.Logf("elapsed=%v output=%v fault=%v visits=%s", elapsed, r.Output, r.Fault, encoded(r.Visits))
			if elapsed != time.Duration(tc.finish)*time.Second || len(r.Visits) != tc.calls+1 || r.Visits[0].Attempts != tc.calls {
				t.Fatal("unexpected clock or trace")
			}
			for _, v := range r.Visits[1:] {
				if v.Attempts != 1 || encoded(v.Bound) != `{"petId":1}` {
					t.Fatal(v)
				}
			}
			if tc.success {
				if r.Output != "ok" || r.Fault != nil {
					t.Fatal(r)
				}
			} else if r.Output != nil || r.Fault["type"] != errorsURL+"timeout" {
				t.Fatal(r)
			}
			env.AssertActivityNumberOfCalls(t, "service", tc.calls)
			env.AssertExpectations(t)
		})
	}
}
