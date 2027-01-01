package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/tbhb-dev/temporal-interpreter/internal/verify"
)

func captureSeatRun(t *testing.T, l *lab, vote, restart string) {
	if os.Getenv("STUDIO_CAPTURE") != "1" {
		return
	}
	t.Helper()
	api := l.api()
	request := func(method, path string, data []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(l.ctx, method, "http://127.0.0.1:8090/api/"+path, bytes.NewReader(data))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		api.ServeHTTP(res, req)
		return res
	}
	run := request("GET", "runs/"+l.queue, nil)
	if run.Code != 200 {
		t.Fatal(run.Body.String())
	}
	cmd := exec.CommandContext(l.ctx, "node", "--input-type=module", "-e", `
 import {capture} from "./web/src/fixtures.ts";
 import {readFileSync} from "node:fs";
 const {definition,input,events}=JSON.parse(readFileSync(0,"utf8"));
 const visits=Array.from(new Map(events.map(e=>[e.call.step,e])).values());
 const seed=capture(definition,visits,visits.length-1);
 const scenario=JSON.parse(seed.source);
 const votes=Object.values(scenario.effects.panel?.[0].branches ?? {}).map(x=>x.data.verdict);
 const bundle={definition,input,scenario};
 const restored={...bundle,scenario:{effects:{...scenario.effects,tally:[{version:8}]}}};
 const result={expected:seed.expected,votes,bundle,restored};
 if(process.argv[1]){
   const latest=visits.filter(v=>v.temporalRun===process.argv[1]);
   const part=capture(definition,latest,latest.length-1);
   const version=latest[0].output.data.current;
   result.path=part.expected;
   result.latest={definition,input,scenario:JSON.parse(part.source)};
   result.baseline={definition,input,scenario:{effects:{readPanel:[{version}]}}};
 }
 console.log(JSON.stringify(result));`, restart)
	cmd.Dir = "../.."
	cmd.Stdin = run.Body
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(raw))
	}
	var seed struct {
		Expected                           []string
		Votes                              []string
		Path                               []string
		Bundle, Restored, Latest, Baseline json.RawMessage
	}
	if err := json.Unmarshal(raw, &seed); err != nil {
		t.Fatal(err)
	}
	replay := func(body json.RawMessage) ([]string, string) {
		t.Helper()
		res := request("POST", "verify", body)
		if res.Code != 200 {
			t.Fatal(res.Code, res.Body.String())
		}
		var report verify.Report
		if err := json.Unmarshal(res.Body.Bytes(), &report); err != nil {
			t.Fatal(err)
		}
		var path []string
		for _, f := range report.Trace {
			path = append(path, f.ID)
		}
		t.Log("capture", vote, seed.Votes, seed.Expected, path, report.Status, report.Incomplete)
		return path, report.Status
	}
	path, status := replay(seed.Bundle)
	if vote == "pending" {
		if len(seed.Votes) != 0 || status != "incomplete" || !slices.Equal(path, []string{"readPanel"}) {
			t.Fatal(path, status)
		}
		if restart != "" {
			if !slices.Equal(seed.Path, []string{"readPanel", "retired"}) {
				t.Fatal(seed.Path)
			}
			path, status = replay(seed.Latest)
			if status != "incomplete" || !slices.Equal(path, []string{"readPanel"}) {
				t.Fatal(path, status)
			}
			path, status = replay(seed.Baseline)
			if status != "exhaustive" || !slices.Equal(path, seed.Path) {
				t.Fatal(path, status)
			}
		}
		return
	}
	want := "finished"
	if slices.Contains(seed.Votes, "unavailable") {
		want = "sleep"
	}
	if len(seed.Votes) != 3 || status != "exhaustive" || len(path) == 0 || path[len(path)-1] != want || slices.Equal(path, seed.Expected) {
		t.Fatal(path, status)
	}
	path, status = replay(seed.Restored)
	if status != "exhaustive" || !slices.Equal(path, seed.Expected) || path[len(path)-1] != "retired" {
		t.Fatal(path, status)
	}
}
