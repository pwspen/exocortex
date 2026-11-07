package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLimits(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	a := &App{}
	if got := a.limits(); got != defaultConfig().Limits {
		t.Fatalf("unset limits should be the defaults, got %+v", got)
	}
	l := defaultConfig().Limits
	l.LookSteps, l.CheckStepMinutes = 3, 7
	if err := a.SetLimits(l); err != nil {
		t.Fatal(err)
	}
	if got, err := loadConfig(); err != nil || got.Limits != l {
		t.Fatalf("saved %+v %v", got.Limits, err)
	}
	look, _ := lookTool(a.limits().LookSteps)["inputSchema"].(map[string]any)["properties"].(map[string]any)["steps"].(map[string]any)
	if look["maxItems"] != 3 {
		t.Errorf("look's schema allows %v steps", look["maxItems"])
	}
	if _, err := runLook("http://127.0.0.1:1/", lookInput{Steps: make([]json.RawMessage, 4)}, a.limits()); err == nil || !strings.Contains(err.Error(), "at most 3") {
		t.Errorf("look took 4 steps: %v", err)
	}
	l.PendingHours = 0
	if a.SetLimits(l) == nil {
		t.Error("accepted a limit of 0")
	}
}

func TestRunPodDiskLimits(t *testing.T) {
	a, _, _ := runpodApp(t)
	c := a.cfg.RunPod
	c.DiskGB, c.MaxDiskGB = 60, 100
	if err := a.SetRunPodConfig(c); err != nil {
		t.Fatal(err)
	}
	r, _ := a.rent([]byte(`{"gpu":"x","hours":1,"purpose":"p"}`))
	if r.DiskGB != 60 {
		t.Errorf("default disk = %d, want 60", r.DiskGB)
	}
	if _, err := a.rent([]byte(`{"gpu":"x","hours":1,"purpose":"p","disk_gb":101}`)); err == nil || !strings.Contains(err.Error(), "1 to 100") {
		t.Errorf("disk over the max: %v", err)
	}
	for _, bad := range []RunPodConfig{{DiskGB: 0, MaxDiskGB: 10, ReadyMinutes: 1}, {DiskGB: 20, MaxDiskGB: 10, ReadyMinutes: 1}, {DiskGB: 1, MaxDiskGB: 10}} {
		bad.MaxHours, bad.DailyCap, bad.Image = 1, 1, "img"
		if a.SetRunPodConfig(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
