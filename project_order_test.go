package main

import (
	"reflect"
	"testing"
)

func TestReorderProject(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{projects: []Project{{Slug: "a"}, {Slug: "b"}, {Slug: "c"}}}
	for _, step := range []struct {
		slug, before string
		want         []string
	}{
		{"c", "a", []string{"c", "a", "b"}},
		{"c", "", []string{"a", "b", "c"}},
		{"a", "a", []string{"a", "b", "c"}},
		{"a", "c", []string{"b", "a", "c"}},
	} {
		if err := a.ReorderProject(step.slug, step.before); err != nil {
			t.Fatal(err)
		}
		ps, err := loadProjects()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range ps {
			got = append(got, p.Slug)
		}
		if !reflect.DeepEqual(got, step.want) {
			t.Fatalf("got %v, want %v", got, step.want)
		}
	}
	before := append([]Project(nil), a.projects...)
	for _, args := range [][2]string{{"missing", "a"}, {"a", "missing"}} {
		if a.ReorderProject(args[0], args[1]) == nil {
			t.Fatal("accepted missing project")
		}
		if !reflect.DeepEqual(a.projects, before) {
			t.Fatal("invalid move changed order")
		}
	}
}
