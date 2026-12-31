package main

import (
	"bytes"
	"encoding/json"
	"github.com/tbhb-dev/simhub"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLab(t *testing.T) {
	raw, err := files.ReadFile("static/late-green.json")
	if err != nil {
		t.Fatal(err)
	}
	var sc simhub.Scenario
	if err = read(bytes.NewReader(raw), &sc); err != nil {
		t.Fatal(err)
	}
	h, err := simhub.Run(sc)
	if err != nil {
		t.Fatal(err)
	}
	server := lab(sc, h)
	call := func(method, path, body string) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, r)
		if rec.Code != 200 {
			t.Fatal(path, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if !strings.Contains(call("GET", "/", ""), "Event timeline") {
		t.Fatal("UI unavailable")
	}
	if err = json.Unmarshal([]byte(call("POST", "/_sim/shrink", string(raw))), &sc); err != nil || len(sc.Steps) != 4 {
		t.Fatal(sc, err)
	}
	sc.Steps = sc.Steps[:1]
	prefix, _ := json.Marshal(sc)
	call("POST", "/_sim/preview", string(prefix))
	path := "/repos/demo/orbit/pulls/7"
	before := call("GET", path, "")
	if !strings.Contains(before, strings.Repeat("b", 40)) || strings.Contains(before, "generation") {
		t.Fatal(before)
	}
	call("POST", "/_sim/live", string(prefix))
	if !strings.Contains(call("GET", path, ""), strings.Repeat("a", 40)) {
		t.Fatal("failed to reset REST view")
	}
	call("POST", "/_sim/step", `{"op":"close","number":7}`)
	if !strings.Contains(call("POST", "/_sim/drain", "{}"), "closed") || strings.TrimSpace(call("POST", "/_sim/drain", "{}")) != "[]" {
		t.Fatal("drain should return the open and close only once")
	}
}
