package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBrokerScope(t *testing.T) {
	calls := 0
	h := proxy(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.String() != base+"/issues/45" || r.Header.Get("Authorization") != "" {
			t.Fatal("unexpected forwarded request")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})}, "test")
	for _, tc := range []struct {
		method, path, key string
		want              int
	}{
		{"GET", "/issues", "bad", 401}, {"GET", "/issues/45", "test", 200},
		{"POST", "/issues", "test", 404}, {"GET", "/issues?state=all", "test", 404},
		{"GET", "/issues/../pulls", "test", 404}, {"GET", "/issues/%2F", "test", 404},
	} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		r.Host = "127.0.0.1:8092"
		r.Header.Set("Authorization", "Bearer "+tc.key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s: %d", tc.method, tc.path, w.Code)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
}
