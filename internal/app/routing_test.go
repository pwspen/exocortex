package app

import (
	"testing"

	"exocortex/agent"
)

func TestAutoSlot(t *testing.T) {
	roster := []Slot{{Name: "A", Agent: "a"}, {Name: "B", Agent: "b"}}
	window := func(used float64, reset int64) Quota {
		return Quota{Windows: []agent.QuotaWindow{{Name: "300m", Used: used, Resets: reset}}}
	}
	for _, tc := range []struct {
		name string
		q    Quota
		want string
	}{
		{"most remaining", Quota{ByAgent: map[string]Quota{"a": window(.8, 200), "b": window(.2, 200)}}, "B"},
		{"tie", Quota{ByAgent: map[string]Quota{"a": window(.2, 200), "b": window(.2, 200)}}, "A"},
		{"expired", Quota{ByAgent: map[string]Quota{"b": window(.1, 50)}}, "A"},
		{"unknown", Quota{}, "A"},
		{"exhausted", Quota{ByAgent: map[string]Quota{"a": window(1, 200)}}, "B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := autoSlot(roster, tc.q, 100)
			if err != nil || got.Name != tc.want {
				t.Fatalf("got %v, %v", got, err)
			}
		})
	}
	q := window(.1, 200)
	q.Windows = append(q.Windows, agent.QuotaWindow{Name: "seven_day", Used: 1, Resets: 200})
	if _, err := autoSlot(roster[:1], Quota{ByAgent: map[string]Quota{"a": q}}, 100); err == nil {
		t.Fatal("exhausted weekly limit must exclude agent")
	}
}

func TestRoleSlotUsesOrderAndSkipsExhaustedHarnesses(t *testing.T) {
	a := &App{cfg: Config{
		Roster:     []Slot{{Name: "A", Agent: "a"}, {Name: "B", Agent: "b"}, {Name: "C", Agent: "c"}},
		ModelRoles: ModelRoles{Guide: []string{"B", "A"}, Worker: []string{"A"}},
	}}
	if s, auto, err := a.roleSlot(roleGuide); err != nil || auto || s.Name != "B" {
		t.Fatalf("guide did not follow its configured order: %v, %t, %v", s, auto, err)
	}
	a.quota.ByAgent = map[string]Quota{"b": {Windows: []QuotaWindow{{Name: "seven_day", Used: 1, Resets: nowMs() + 100000}}}}
	if s, auto, err := a.roleSlot(roleGuide); err != nil || auto || s.Name != "A" {
		t.Fatalf("guide did not fall back after exhaustion: %v, %t, %v", s, auto, err)
	}
	a.quota.ByAgent["a"] = a.quota.ByAgent["b"]
	if _, _, err := a.roleSlot(roleWorker); err == nil {
		t.Fatal("worker fell outside its configured slots")
	}
	a.cfg.ModelRoles.Worker = nil
	if s, auto, err := a.roleSlot(roleWorker); err != nil || !auto || s.Name != "C" {
		t.Fatalf("unconfigured worker did not use Auto: %v, %t, %v", s, auto, err)
	}
}
