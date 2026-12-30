package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// No Temporal client, DB, or agent provider. A verification request must be
// answerable with the request body alone, on the local API listener only.
func TestVerifyAPI(t *testing.T) {
	s := server{}
	api := s.api()
	const graph = `{"name":"one","version":1,"budget":1,"entry":"done","types":{"Count":{"n":"int"}},"nodes":[{"id":"done","kind":"end","accept":["Count"]}]}`
	for _, tc := range []struct {
		path, body string
		code       int
		contains   string
	}{
		{"/api/validate", graph, 200, `"maximum":9007199254740991`},
		{"/api/validate?input", `{"definition":` + graph + `,"input":{"tag":"Count","data":{"n":"one"}}}`, 400, "Count.n must be int"},
		{"/api/verify", `{"scenario":{"model":"atomic"}}`, 200, `"states":11`},
		{"/api/verify", `{"scenario":{"typo":true}}`, 400, "unknown field"},
		{"/api/verify", `{"scenario":{"model":"withdrawal","limit":1}}`, 200, `"status":"incomplete"`},
	} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:8090"+tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.contains) {
			t.Errorf("%s got %d %s", tc.path, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	s.webhook().ServeHTTP(w, httptest.NewRequest("POST", "/api/verify", nil))
	if w.Code != 404 {
		t.Fatal("verify reachable on webhook")
	}
}
