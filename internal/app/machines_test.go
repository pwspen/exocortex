package app

import (
	"testing"
	"time"

	"exocortex/internal/machines"
)

func TestMachineStaleSnapshot(t *testing.T) {
	old := machines.Machine{ID: "podman", Ready: true, Success: 10, Memory: &machines.Resource{Used: 8, Total: 10}, Containers: []machines.Container{{ID: "123", Name: "exo-chat1"}}}
	next := retainMachineReadings(machines.Machine{ID: "podman", Checked: 20, Errors: []string{"deadline exceeded"}}, old)
	if next.Ready || next.Success != 10 || next.Checked != 20 || next.Memory.Used != 8 || len(next.Containers) != 1 || len(next.Errors) != 1 {
		t.Fatalf("stale snapshot: %+v", next)
	}
	a := &App{chats: map[string]*Chat{"chat1": {ID: "chat1", Short: "Fix crash"}}}
	a.machines.items = []machines.Machine{next}
	a.machines.checked = time.Now()
	view := a.machineView()
	if view.Default != "host" || view.Items[0].Containers[0].Title != "Fix crash" || view.Items[0].Containers[0].Chat != "chat1" {
		t.Fatalf("view: %+v", view)
	}
	if a.machines.items[0].Containers[0].Chat != "" {
		t.Fatal("view mutated cached snapshot")
	}
	recovered := retainMachineReadings(machines.Machine{Ready: true, Success: 30}, next)
	if recovered.Success != 30 || recovered.Memory != nil || len(recovered.Containers) != 0 {
		t.Fatal("recovered snapshot retained stale readings")
	}
}
