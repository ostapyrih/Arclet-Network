package main

import (
	"context"
	"net/http/httptest"
	"testing"
)

func TestStatus(t *testing.T) {
	for _, test := range []struct {
		ok   bool
		code int
		body string
	}{
		{true, 200, `{"protocol":1,"ready":true}`}, {false, 503, `{"protocol":1,"ready":false}`}} {
		h := routes(func(context.Context) bool { return test.ok })
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/status", nil))
		if w.Code != test.code || w.Body.String() != test.body || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(w)
		}
	}
}
