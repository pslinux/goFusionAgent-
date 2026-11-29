package main

import "testing"

func TestPortOf(t *testing.T) {
	cases := map[string]string{
		"":               ":8890",
		":8890":          ":8890",
		"127.0.0.1:9000": ":9000",
		"0.0.0.0:8080":   ":8080",
		"[::1]:9999":     ":9999",
	}
	for in, want := range cases {
		if got := portOf(in); got != want {
			t.Errorf("portOf(%q)=%q want %q", in, got, want)
		}
	}
}

func TestDeriveLocalURL(t *testing.T) {
	cases := []struct{ listen, current, want string }{
		{":8890", "http://127.0.0.1:8890", "http://127.0.0.1:8890"},
		{":9000", "http://127.0.0.1:8890", "http://127.0.0.1:9000"},
		{":9000", "", "http://127.0.0.1:9000"},
		{":9000", "http://192.168.1.5:8890", "http://192.168.1.5:8890"},
		{"127.0.0.1:9100", "http://127.0.0.1:8890", "http://127.0.0.1:9100"},
	}
	for _, c := range cases {
		if got := deriveLocalURL(c.listen, c.current); got != c.want {
			t.Errorf("deriveLocalURL(%q,%q)=%q want %q", c.listen, c.current, got, c.want)
		}
	}
}
