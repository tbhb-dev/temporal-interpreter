package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebhookIsolation(t *testing.T) {
	s := server{secret: []byte("test")}
	h := s.webhook()
	body := `{"action":"opened","repository":{"full_name":"tbhb-dev/temporal-interpreter"},"issue":{"id":1}}`
	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(body))
	signature := fmt.Sprintf("sha256=%x", mac.Sum(nil))
	for _, tc := range []struct {
		path, method, body, sig string
		want                    int
	}{
		{"/api/runs", "GET", "", "", 404},
		{"/issues", "GET", "", "", 404},
		{"/", "GET", "", "", 405},
		{"/", "POST", body, "", 401},
		{"/", "POST", body + " ", signature, 401},
		{"/", "POST", body, signature, 204},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("X-Hub-Signature-256", tc.sig)
		r.Header.Set("X-GitHub-Event", "issues")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s %s got %d want %d", tc.method, tc.path, w.Code, tc.want)
		}
	}
}
