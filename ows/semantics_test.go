package ows

import (
	"fmt"
	"testing"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

const header = `document: {dsl: '1.1.0', namespace: local, name: probe, version: '1.0.0'}
do:
`
const guarded = header + `  - bind:
      if: '${ .enabled }'
      input:
        from: '${ if .payload then .payload else error("missing") end }'
      set:
        item: '${ .key }'
      output:
        as: '${ .item }'
`

func TestRawGuard(t *testing.T) {
	def := decode(t, guarded).(object)
	for _, enabled := range []bool{false, true} {
		raw := object{"enabled": enabled}
		var want any = raw
		if enabled {
			raw["payload"] = object{"key": "${ error(\"data\") }"}
			want = raw["payload"].(object)["key"]
		}
		r := runLocal(t, request{Def: def, Input: raw})
		if r.Fault != nil || len(r.Visits) != 1 || r.Visits[0].Skipped == enabled || r.Visits[0].Attempts != map[bool]int{false: 0, true: 1}[enabled] || encoded(r.Output) != encoded(want) {
			t.Fatalf("guard trace enabled=%v: %s", enabled, encoded(r))
		}
		t.Log(encoded(r))
	}
	r := runLocal(t, request{Def: def, Input: object{"enabled": true}})
	if r.Fault["type"] != errorsURL+"expression" || r.Visits[0].Attempts != 0 {
		t.Fatal(r)
	}
}

const retryDef = header + `  - recover:
      input:
        from: '${ .payload }'
      try:
        - lookup:
            call: http
            with:
              method: get
              endpoint:
                uri: https://petstore.swagger.io/v2/pet/{petId}
      catch:
        errors:
          with:
            status: 503
        retry:
          limit:
            attempt:
              count: 1
`

func TestBoundRetry(t *testing.T) {
	for _, failures := range []int{1, 2} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		var seen []string
		env.RegisterActivityWithOptions(func(c call) (response, error) {
			seen = append(seen, encoded(c.Input))
			if len(seen) <= failures {
				return response{Fault: fault("communication", 503, "unavailable")}, nil
			}
			return service(c)
		}, activity.RegisterOptions{Name: "service"})
		env.ExecuteWorkflow(interpret, request{Def: decode(t, retryDef).(object), Input: object{"payload": object{"petId": 1}}})
		var r result
		if err := env.GetWorkflowResult(&r); err != nil {
			t.Fatal(err)
		}
		if len(seen) != 2 || seen[0] != `{"petId":1}` || seen[1] != seen[0] || len(r.Visits) != 3 || r.Visits[0].Attempts != 2 {
			t.Fatal(seen, r)
		}
		if failures == 1 && (r.Fault != nil || encoded(r.Output) != `{"id":1,"name":"Milou","status":"available"}`) || failures == 2 && fmt.Sprint(r.Fault["status"]) != "503" {
			t.Fatal(r)
		}
		t.Logf("inputs=%v wrapper attempts=%d fault=%v", seen, r.Visits[0].Attempts, r.Fault)
	}
}

const waitDef = header + `  - pause:
      wait: {seconds: 1}
`

func TestWait(t *testing.T) {
	r := runLocal(t, request{Def: decode(t, waitDef).(object), Input: "before"})
	if r.Fault != nil || r.Output != "before" || len(r.Visits) != 1 || r.Visits[0].Attempts != 1 {
		t.Fatal(r)
	}
}

func TestSupplementalDefinitions(t *testing.T) {
	s := releaseSchema(t)
	if s == nil {
		t.Skip("set OWS_SCHEMA for release validation")
	}
	for name, def := range map[string]string{"guard": guarded, "retry": retryDef, "listen": listenDef, "race": raceDef, "emit": emitDef, "wait": waitDef} {
		if err := s.Validate(decode(t, def)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
