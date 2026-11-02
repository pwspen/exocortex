package main

import (
	"slices"
	"testing"
)

func TestParseLock(t *testing.T) {
	npm := []byte(`{"packages":{"":{"name":"x"},"node_modules/a":{"version":"1.0.0"},"node_modules/a/node_modules/@s/b":{"version":"2.0.0"},"packages/l":{"version":"1.0.0"},"node_modules/l":{"resolved":"packages/l","link":true}}}`)
	got := parseLock("package-lock.json", npm)
	if len(got) != 2 || !slices.Contains(got, dep{"npm", "a", "1.0.0"}) || !slices.Contains(got, dep{"npm", "@s/b", "2.0.0"}) {
		t.Errorf("npm: %v", got)
	}
	gomod := []byte("module m\n\ngo 1.27\n\nrequire example.com/a v1.2.3\nrequire (\n\tgithub.com/b/c v0.1.0 // indirect\n)\n")
	if got := parseLock("go.mod", gomod); len(got) != 2 || got[1].name != "github.com/b/c" {
		t.Errorf("go: %v", got)
	}
	uv := []byte("[[package]]\nname = \"me\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\n\n[[package]]\nname = \"ruff\"\nversion = \"0.9.0\"\nsource = { registry = \"https://pypi.org/simple\" }\n")
	if got := parseLock("uv.lock", uv); len(got) != 1 || got[0] != (dep{"pypi", "ruff", "0.9.0"}) {
		t.Errorf("uv: %v", got)
	}
}
