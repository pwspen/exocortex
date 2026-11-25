package app

import (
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
	l.CheckStepMinutes = 7
	if err := a.SetLimits(l); err != nil {
		t.Fatal(err)
	}
	if got, err := loadConfig(); err != nil || got.Limits != l {
		t.Fatalf("saved %+v %v", got.Limits, err)
	}
	l.PendingHours = 0
	if a.SetLimits(l) == nil {
		t.Error("accepted a limit of 0")
	}
	l.PendingHours = 1
	for _, bad := range [][2]int{{4, 4}, {5, 2}, {1, 14}} {
		l.TokenBlocksFrom, l.TokenBlocksTo = bad[0], bad[1]
		if a.SetLimits(l) == nil {
			t.Errorf("accepted token blocks %v", bad)
		}
	}
	l.TokenBlocksFrom, l.TokenBlocksTo = 3, 9
	l.LineBlocksFrom = -1
	if a.SetLimits(l) == nil {
		t.Error("accepted line blocks from below 1 line")
	}
	l.LineBlocksFrom = 0
	if err := a.SetLimits(l); err != nil {
		t.Errorf("line blocks from 1 line: %v", err)
	}
}

func TestRunPodDiskLimits(t *testing.T) {
	a, _, _ := runpodApp(t)
	c := a.cfg.RunPod
	c.DiskGB, c.MaxDiskGB = 60, 100
	if err := a.SetRunPodConfig(c); err != nil {
		t.Fatal(err)
	}
	r, _, _, _ := a.rent([]byte(`{"gpu":"RTX4090","hours":1,"purpose":"p"}`))
	if r.DiskGB != 60 {
		t.Errorf("default disk = %d, want 60", r.DiskGB)
	}
	if _, _, _, err := a.rent([]byte(`{"gpu":"x","hours":1,"purpose":"p","disk_gb":101}`)); err == nil || !strings.Contains(err.Error(), "1 to 100") {
		t.Errorf("disk over the max: %v", err)
	}
	for _, bad := range []RunPodConfig{{DiskGB: 0, MaxDiskGB: 10, ReadyMinutes: 1}, {DiskGB: 20, MaxDiskGB: 10, ReadyMinutes: 1}, {DiskGB: 1, MaxDiskGB: 10}} {
		bad.MaxHours, bad.DailyCap, bad.Image = 1, 1, "img"
		if a.SetRunPodConfig(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
