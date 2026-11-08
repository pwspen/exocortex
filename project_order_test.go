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

func TestArchiveProjectPreservesRegistrationAndChats(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{projects: []Project{{Slug: "a"}, {Slug: "b", Base: "main"}}, chats: map[string]*Chat{"c": {ID: "c", Project: "b", Status: StatusIdle}}}
	original := a.chats["c"]
	for _, archived := range []bool{true, false} {
		if err := a.SetProjectArchived("b", archived); err != nil {
			t.Fatal(err)
		}
		ps, err := loadProjects()
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) != 2 || ps[1].Slug != "b" || ps[1].Base != "main" || ps[1].Archived != archived || a.chats["c"] != original {
			t.Fatalf("state lost: %+v", ps)
		}
	}
	if a.SetProjectArchived("missing", true) == nil {
		t.Fatal("accepted missing project")
	}
}

func TestArchivedProjectChatsDoNotExpire(t *testing.T) {
	a := &App{cfg: Config{ChatLifetimeMinutes: 1}, projects: []Project{{Slug: "p", Archived: true}}, chats: map[string]*Chat{"c": {ID: "c", Project: "p", Status: StatusIdle, SeenAt: 1}}}
	if got := a.staleChats(120001); len(got) != 0 {
		t.Fatalf("archived chat expired: %v", got)
	}
	a.projects[0].Archived = false
	if got := a.staleChats(120001); len(got) != 1 {
		t.Fatalf("expiry did not resume: %v", got)
	}
}
