package app

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"time"

	"exocortex/internal/machines"
)

type machineState struct {
	mu      sync.Mutex
	checked time.Time
	items   []machines.Machine
}
type machineView struct {
	Default string             `json:"default"`
	Items   []machines.Machine `json:"items"`
}

// Diagnostics are independent of sandbox startup and never build or restart anything.
// A short shared cache prevents multiple viewers from piling probes onto a sick VM.
func (a *App) machineView() machineView {
	a.machines.mu.Lock()
	defer a.machines.mu.Unlock()
	if time.Since(a.machines.checked) > 5*time.Second {
		bin := ""
		if o, ok := a.sandboxes[SandboxPodman].(*ociSandbox); ok {
			bin, _ = o.bin()
		}
		next := machines.Collect(context.Background(), bin, machines.Command)
		for i := range next {
			if i < len(a.machines.items) {
				next[i] = retainMachineReadings(next[i], a.machines.items[i])
			}
		}
		a.machines.items = next
		a.machines.checked = time.Now()
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	// Clone containers before attaching current chat names to cached readings.
	items := append([]machines.Machine(nil), a.machines.items...)
	for i := range items {
		items[i].Containers = append([]machines.Container(nil), items[i].Containers...)
		for j := range items[i].Containers {
			c := &items[i].Containers[j]
			if chat := a.chats[strings.TrimPrefix(c.Name, "exo-")]; strings.HasPrefix(c.Name, "exo-") && chat != nil {
				c.Chat = chat.ID
				c.Title = cmp.Or(chat.Short, chat.Title, chat.ID)
			}
		}
	}
	return machineView{Default: cmp.Or(a.cfg.Sandbox, SandboxHost), Items: items}
}

func retainMachineReadings(next, old machines.Machine) machines.Machine {
	if next.Ready {
		return next
	}
	next.Success = old.Success
	next.CPU = old.CPU
	next.CPUs = old.CPUs
	next.Memory = old.Memory
	next.Disk = old.Disk
	next.Containers = old.Containers
	if next.Limits == "" {
		next.Limits = old.Limits
	}
	return next
}
