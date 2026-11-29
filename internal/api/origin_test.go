package api

import (
	"net/http/httptest"
	"testing"
)

func TestOriginAllowed(t *testing.T) {
	cases := []struct {
		name   string
		origin string
		host   string
		want   bool
	}{
		{"no origin", "", "127.0.0.1:8890", true},
		{"same origin", "http://127.0.0.1:8890", "127.0.0.1:8890", true},
		{"localhost dev", "http://localhost:5173", "127.0.0.1:8890", true},
		{"loopback ipv6", "http://[::1]:5173", "127.0.0.1:8890", true},
		{"evil site", "https://evil.example.com", "127.0.0.1:8890", false},
		{"lookalike host", "http://127.0.0.1.evil.com", "127.0.0.1:8890", false},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", "http://"+c.host+"/api/terminal/x", nil)
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if got := originAllowed(req); got != c.want {
			t.Errorf("%s: originAllowed=%v want %v", c.name, got, c.want)
		}
	}
}
