package app

import (
	"fmt"
	"strings"
	"testing"
)

func TestPreviewPortNames(t *testing.T) {
	names, err := previewPortNames([]string{" WEB_PORT", "GRPC_PORT", "WEB_PORT"})
	if err != nil || fmt.Sprint(names) != "[GRPC_PORT WEB_PORT]" {
		t.Errorf("names are trimmed, sorted and unique: %v %v", names, err)
	}
	for _, bad := range []string{"PORT", "HOST", "port", "2ND", "A-B", ""} {
		if _, err := previewPortNames([]string{bad}); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", bad)) {
			t.Errorf("%q is refused by name: %v", bad, err)
		}
	}
	names, err = previewPortNames([]string{"A", "B", "C", "D", "E"})
	if err == nil || !strings.Contains(err.Error(), "at most 4") || len(names) != 4 {
		t.Errorf("more than four extras are refused, keeping four: %v %v", names, err)
	}
	if names, err := previewPortNames(nil); err != nil || len(names) != 0 {
		t.Errorf("no names is fine: %v %v", names, err)
	}
}

func TestChatPortsInOrder(t *testing.T) {
	c := Chat{Port: 4000, Ports: map[string]int{"WEB_PORT": 4002, "GRPC_PORT": 4001}}
	if got := fmt.Sprint(c.ports()); got != "[4000 4001 4002]" {
		t.Errorf("PORT first, then the extras by name: %s", got)
	}
	if got := strings.Join(c.portEnv(), " "); got != "GRPC_PORT=4001 WEB_PORT=4002" {
		t.Errorf("each extra is a variable: %s", got)
	}
	if got := fmt.Sprint(Chat{}.ports()); got != "[]" {
		t.Errorf("a chat without ports publishes none: %s", got)
	}
}

func TestAllocatePortsAreDistinct(t *testing.T) {
	ports, err := allocatePorts([]string{"A", "B", "C"})
	if err != nil || len(ports) != 3 {
		t.Fatalf("%v %v", ports, err)
	}
	seen := map[int]bool{}
	for _, p := range ports {
		if p == 0 || seen[p] {
			t.Errorf("ports repeat or are unset: %v", ports)
		}
		seen[p] = true
	}
	if ports, err := allocatePorts(nil); err != nil || ports != nil {
		t.Errorf("no names reserve nothing: %v %v", ports, err)
	}
}
