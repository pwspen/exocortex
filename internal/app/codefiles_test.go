package app

import "testing"

func TestCountsAsCode(t *testing.T) {
	cases := map[string]string{
		"main.go":                     "Go",
		"web/src/app.tsx":             "TypeScript",
		"scripts/run.py":              "Python",
		"main_test.go":                "",
		"src/app.test.ts":             "",
		"tests/thing.py":              "",
		"pkg/test_thing.py":           "",
		"vendor/lib/a.go":             "",
		"web/node_modules/x/index.js": "",
		"web/dist/app.js":             "",
		"a/bundle.min.js":             "",
		"api/types.pb.go":             "",
		"src/types.d.ts":              "",
		"README.md":                   "",
		"package.json":                "",
		"web/package-lock.json":       "",
		"contest/solution.py":         "Python",
		"src/latest.ts":               "TypeScript",
	}
	for path, want := range cases {
		if got := countsAsCode(path); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestBiomeGroups(t *testing.T) {
	got := biomeGroups([]string{"web/biome.json", "web/src/a.ts", "tools/b.ts", "main.go"}, []string{"web/src/a.ts", "tools/b.ts"})
	if len(got) != 2 || len(got["web"]) != 1 || got["web"][0] != "src/a.ts" || got["."][0] != "tools/b.ts" {
		t.Errorf("%v", got)
	}
}
