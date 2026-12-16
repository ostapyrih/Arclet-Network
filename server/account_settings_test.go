package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountSettingsValidation(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		valid       bool
	}{
		{"  ", "", true},
		{"  Марія 👩‍💻  ", "Марія 👩‍💻", true},
		{strings.Repeat("💚", 64), strings.Repeat("💚", 64), true},
		{strings.Repeat("💚", 65), strings.Repeat("💚", 65), false},
		{"Arclet\n", "", false},
		{"A\u2028B", "", false},
		{"A\u202eB", "", false},
	} {
		got, valid := normalizeAccountName(tc.input)
		if got != tc.want || valid != tc.valid {
			t.Errorf("name validation for %q = %q,%t; want %q,%t", tc.input, got, valid, tc.want, tc.valid)
		}
	}
	for _, tc := range []struct {
		input, want string
		valid       bool
	}{
		{" \t ", "", true},
		{" test+arclet@example.test ", "test+arclet@example.test", true},
		{"Test <test@example.test>", "Test <test@example.test>", false},
		{"a@example.test,b@example.test", "a@example.test,b@example.test", false},
		{strings.Repeat("a", 250) + "@example.test", "", false},
	} {
		got, valid := normalizeAccountEmail(tc.input)
		if got != tc.want || valid != tc.valid {
			t.Errorf("email validation for %q = %q,%t; want %q,%t", tc.input, got, valid, tc.want, tc.valid)
		}
	}
}

func TestAccountSettingsRejectsCrossOriginAndNonCookieRequests(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, site, origin string
		want                            int
	}{
		{"anonymous", "application/json", "same-origin", "https://arclet.example", 401},
		{"cross-site", "application/json", "cross-site", "https://other.example", 403},
		{"sibling", "application/json", "same-site", "https://other.arclet.example", 403},
		{"foreign-origin", "application/json", "", "https://other.example", 403},
		{"not-json", "text/plain", "same-origin", "", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://arclet.example/api/v1/id/account-settings", strings.NewReader("{}"))
			req.SetPathValue("op", "account-settings")
			req.Header.Set("Content-Type", tc.contentType)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			req.Header.Set("Origin", tc.origin)
			res := httptest.NewRecorder()
			accountSettingsHTTP(nil, &limiter{}, make(chan struct{}, 4))(res, req)
			if res.Code != tc.want || res.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected status/headers: %d / %v", res.Code, res.Header())
			}
		})
	}
}
