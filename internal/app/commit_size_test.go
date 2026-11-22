package app

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"exocortex/internal/jsonfile"
)

func TestCommitLimitAndCounts(t *testing.T) {
	if commitLimit(4) != 10000 || lines(commitLimit(6)) != "1,000,000" || lines(10) != "10" {
		t.Fatal("limit is 10 to the magnitude")
	}
	out := "12\t3\ta.go\n-\t-\timg.png\n900\t0\tpackage-lock.json\n50\t50\tvendor/x.go\n"
	if adds, dels := numstatSize(out, []string{"vendor/"}); adds != 12 || dels != 3 {
		t.Fatalf("binary, lock and exempt files count: +%d -%d", adds, dels)
	}
	if sizeProblem("x", 10, 10, 10) != "" || !strings.Contains(sizeProblem("x", 1, 11, 10), "deletes 11") {
		t.Fatal("only counts over the limit are problems")
	}
}

func TestCommitSizeSteps(t *testing.T) {
	dir := t.TempDir()
	gitInit(t, dir)
	write(t, dir, "README.md", "base\n")
	commitAll(t, dir, "base")
	if out, err := exec.Command("git", "-C", dir, "checkout", "-qb", "chat").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	write(t, dir, "small.go", "package x\n")
	write(t, dir, "go.sum", strings.Repeat("dep\n", 50))
	commitAll(t, dir, "small")
	if step := branchSize(dir, "main", nil, 10); !step.OK {
		t.Fatalf("lockfile lines counted: %s", step.Output)
	}
	write(t, dir, "big.go", strings.Repeat("x\n", 11))
	write(t, dir, "notes.go", strings.Repeat("y\n", 11))
	if out, err := exec.Command("git", "-C", dir, "add", "big.go").CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	if step := stagedSize(dir, "", nil, 10); step.OK || !strings.Contains(step.Output, "adds 11") {
		t.Fatalf("staged commit over the limit passed: %+v", step)
	}
	if step := stagedSize(dir, "", []string{"big.go"}, 10); !step.OK {
		t.Fatalf("exempt path counted: %s", step.Output)
	}
	commitAll(t, dir, "big")
	step := branchSize(dir, "main", nil, 10)
	if step.OK || !strings.Contains(step.Output, `"big" adds 22`) || strings.Contains(step.Output, `"small"`) {
		t.Fatalf("wanted only the big commit flagged: %s", step.Output)
	}
}

func TestHomeLimitsKeepOtherSettings(t *testing.T) {
	home := t.TempDir()
	if err := jsonfile.Write(filepath.Join(home, "config.json"), map[string]any{"listen": "x"}); err != nil {
		t.Fatal(err)
	}
	if err := writeHomeLimits(home, Limits{CommitMagnitude: 3}); err != nil {
		t.Fatal(err)
	}
	var cfg Config
	if err := jsonfile.Read(filepath.Join(home, "config.json"), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != "x" || cfg.Limits.CommitMagnitude != 3 {
		t.Fatalf("home config: %+v", cfg)
	}
}
