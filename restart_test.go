package main

import "testing"

func TestRestartNeeded(t *testing.T) {
	for _, tc := range []struct {
		files []string
		want  string
	}{
		{[]string{"README.md", "loc.svg"}, ""},
		{[]string{"web/src/main.tsx", "loc.svg"}, "frontend"},
		{[]string{"web/src/app.css", "server.go"}, "backend"},
		{[]string{"allowlist.json"}, "backend"},
		{[]string{""}, ""},
	} {
		if got := restartNeeded(tc.files); got != tc.want {
			t.Errorf("restartNeeded(%q) = %q, want %q", tc.files, got, tc.want)
		}
	}
}
