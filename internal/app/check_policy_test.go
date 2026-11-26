package app

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"exocortex/agent"
	"exocortex/internal/jsonfile"
)

func TestCheckPolicyPersistence(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	p := Project{Slug: "p", Repo: t.TempDir(), Path: "."}
	other := Project{Slug: "other"}
	home := filepath.Join(sandboxDir(), "existing-chat", "projects.json")
	if err := jsonfile.Write(home, []Project{p, other}); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: []Project{p, other}, checks: map[string]*CheckResult{"p": {OK: true}}, hub: &Hub{}}
	policy := CheckPolicy{Disabled: []string{"format", "dependencies"}, ReadmeMaxLines: 120}
	req := httptest.NewRequest("POST", "http://127.0.0.1/api/projects/p/check-policy", strings.NewReader(`{"disabled":["format","dependencies"],"readme_max_lines":120}`))
	token, err := apiToken()
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	a.routes().ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("%d %s", response.Code, response.Body.String())
	}
	saved, err := loadProjects()
	if err != nil {
		t.Fatal(err)
	}
	var contained []Project
	if err := jsonfile.Read(home, &contained); err != nil {
		t.Fatal(err)
	}
	for _, projects := range [][]Project{saved, a.projects, contained} {
		if !reflect.DeepEqual(projects[0].CheckPolicy, policy) || !reflect.DeepEqual(projects[1], other) {
			t.Fatalf("policy was not scoped and persisted: %+v", projects)
		}
	}
	if a.checks["p"] != nil {
		t.Fatal("old results retained")
	}
	for _, policy := range []CheckPolicy{{Disabled: []string{"typo"}}, {ReadmeMaxLines: -1}, {ReadmeMaxLines: 10001}} {
		if err := a.SetCheckPolicy("p", policy); err == nil {
			t.Fatalf("accepted invalid policy: %+v", policy)
		}
	}
	if err := a.SetCheckPolicy("missing", CheckPolicy{}); err == nil {
		t.Fatal("accepted missing project")
	}
	if err := a.SetCheckPolicy(chatsProject, CheckPolicy{}); err == nil {
		t.Fatal("changed managed workspace")
	}
}

func TestPolicyChecksSkipCommandsAndKeepIndependentRequirements(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	root := t.TempDir()
	gitInit(t, root)
	if err := os.MkdirAll(filepath.Join(root, "new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "excepted"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, root, "new/file.zig", "unsupported\n")
	write(t, root, "README.md", "one\ntwo\nthree\n")
	write(t, root, "exo.json", `{"readme_max_lines":2,"exempt":["excepted/"]}`)
	write(t, root, "excepted/file.zig", "exempt\n")
	// Invalid locks must not reach registry parsing when dependency age is off.
	write(t, root, "package-lock.json", "invalid JSON")
	// No JS tools should be installed when all three language checks are off.
	write(t, root, "main.ts", "invalid TypeScript")
	a := &App{}
	policy := CheckPolicy{Disabled: slices.Clone(checkNames)}
	assertStep := func(res CheckResult, name string, ok, skipped bool) {
		t.Helper()
		for _, step := range res.Steps {
			if step.Step == name {
				if step.OK != ok || step.Skipped != skipped {
					t.Fatalf("%s: %+v", name, step)
				}
				return
			}
		}
		t.Fatalf("missing %s: %+v", name, res)
	}
	res := a.runCheckSteps(Project{CheckPolicy: policy}, root, true, false)
	if !res.OK || len(res.Steps) != len(checkNames) {
		t.Fatalf("disabled checks: %+v", res)
	}
	for _, name := range checkNames {
		assertStep(res, name, true, true)
	}
	if _, err := os.Stat(toolsDir()); !os.IsNotExist(err) {
		t.Fatal("provisioned disabled tools")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "main.ts")); string(got) != "invalid TypeScript" {
		t.Fatal("disabled formatting rewrote source")
	}
	// Each README policy works with the other disabled; the override beats exo.json.
	for _, name := range []string{"readme", "readme_length", "language"} {
		one := policy
		one.Disabled = slices.DeleteFunc(slices.Clone(policy.Disabled), func(s string) bool { return s == name })
		res := a.runCheckSteps(Project{CheckPolicy: one}, root, false, false)
		assertStep(res, name, false, false)
		if name == "readme" && strings.Contains(res.Steps[len(res.Steps)-1].Output, "excepted") {
			t.Fatal("lost folder exemption")
		}
		if name == "readme_length" {
			one.ReadmeMaxLines = 3
			assertStep(a.runCheckSteps(Project{CheckPolicy: one}, root, false, false), name, true, false)
		}
	}
	// The merge's format-only pass also honors disabled formatting.
	res = a.runCheckSteps(Project{CheckPolicy: policy}, root, true, true)
	if !res.OK || len(res.Steps) != 1 {
		t.Fatalf("format-only: %+v", res)
	}
	assertStep(res, "format", true, true)
}

func TestLanguageCheckToggles(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	root := t.TempDir()
	gitInit(t, root)
	write(t, root, "main.go", "package main\n")
	// Controlled commands make accidental execution of a disabled step fail.
	fail := []string{"sh", "-c", "exit 1"}
	catalog := []Toolchain{{ID: "fixture", Name: "Fixture", Extensions: []string{".go"},
		Commands: map[string][]string{formatWrite: fail, "lint": fail, "types": fail}}}
	for _, name := range []string{"format", "lint", "types"} {
		disabled := slices.DeleteFunc(slices.Clone(checkNames), func(s string) bool { return s == name })
		a := &App{projects: []Project{{Slug: "p", CheckPolicy: CheckPolicy{Disabled: disabled}, Toolchains: catalog, LanguageChoices: map[string]bool{"fixture": true}}}}
		// A stale Project snapshot must use the current policy, as after-turn and merge do.
		res := a.runCheckSteps(Project{Slug: "p"}, root, true, false)
		failures := 0
		for _, step := range res.Steps {
			if !step.OK {
				failures++
				if step.Step != name {
					t.Fatalf("executed disabled step: %+v", step)
				}
			}
		}
		if failures != 1 {
			t.Fatalf("wanted only %s to run: %+v", name, res)
		}
	}
}

func TestCheckPolicyGuidance(t *testing.T) {
	root := t.TempDir()
	write(t, root, "exo.json", `{"readme_max_lines":90}`)
	p := Project{Repo: root, Path: "."}
	a := &App{}
	guide := a.agentGuide(p, checkPolicyGuide(p, p.Dir(), 4))
	for _, want := range []string{"Every folder with files needs", "at most 90 lines", "at least a week old", "add at most 10,000 lines"} {
		if !strings.Contains(guide, want) {
			t.Fatalf("missing %q: %s", want, guide)
		}
	}
	p.CheckPolicy = CheckPolicy{Disabled: slices.Clone(checkNames)}
	guide = a.agentGuide(p, checkPolicyGuide(p, p.Dir(), 4))
	for _, unwanted := range []string{"Every folder with files needs", "at most 90 lines", "must be at least a week old", "Each commit may add", "Formatting, linting and type checks run automatically"} {
		if strings.Contains(guide, unwanted) {
			t.Fatalf("disabled requirement still in briefing: %q", unwanted)
		}
	}
	// Legacy projects decode with every check enabled.
	var legacy Project
	if err := json.Unmarshal([]byte(`{"slug":"old"}`), &legacy); err != nil {
		t.Fatal(err)
	}
	for _, name := range checkNames {
		if !legacy.CheckPolicy.enabled(name) {
			t.Fatalf("legacy disabled %s", name)
		}
	}
}

func TestPolicyCLIAndContainerChecks(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	root := t.TempDir()
	gitInit(t, root)
	write(t, root, "main.go", "invalid Go\n")
	if _, err := git(root, "add", "."); err != nil {
		t.Fatal(err)
	}
	p := Project{Slug: "p", Repo: root, Path: ".", CheckPolicy: CheckPolicy{Disabled: slices.Clone(checkNames)}}
	if err := saveProjects([]Project{p}); err != nil {
		t.Fatal(err)
	}
	// The standalone sandbox process resolves the same policy as a hook.
	out := runTestCLI(t, root, "sandbox-check", root, "--project", "p")
	var res CheckResult
	if err := json.Unmarshal(out, &res); err != nil || !res.OK || len(res.Steps) != len(checkNames) {
		t.Fatalf("sandbox lost policy: %s (%v)", out, err)
	}
	for _, step := range res.Steps {
		if !step.Skipped {
			t.Fatalf("sandbox ran disabled check: %+v", step)
		}
	}
	out = runTestCLI(t, root, "check")
	if strings.Count(string(out), "(skipped)") != len(checkNames) {
		t.Fatalf("CLI lost skips: %s", out)
	}
	// Invalid source is allowed through the commit hook when its checks are off.
	runTestCLI(t, root, "check", "--hook")
}

func TestPolicyReachesResumedChatWithContext(t *testing.T) {
	isolatedGitHooks(t)
	a, c, run, _ := mergeSetup(t)
	t.Setenv("EXO_HOME", t.TempDir())
	a.projects[0].CheckPolicy = CheckPolicy{Disabled: []string{"readme", "dependencies"}}
	c.Session = "existing-session"
	_, err := a.Send(c.ID, Reply{Text: "Continue", Context: []ContextItem{{Kind: "file", Path: "f.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	got := <-run.sent
	for _, want := range []string{"Current exo check policy", "Skipped: readme, dependencies.", `<file path="f.txt">`, "Continue"} {
		if !strings.Contains(got, want) {
			t.Fatalf("lost %q in resumed turn: %s", want, got)
		}
	}
}

// policyRunner records both parts of the model input and can reject a send.
type policyRunner struct {
	quietRunner
	host         host
	prompt, text string
	err          error
}

func (r *policyRunner) Send(c agent.Chat, _ []Msg, text string, _ []Image) (string, error) {
	prompt, err := r.host.Prompt(c, "session", c.Session != "")
	if err != nil {
		return "", err
	}
	r.prompt, r.text = prompt, text
	return "session", r.err
}

func TestPolicyDeliveredOnceAcrossResumeAndRetry(t *testing.T) {
	isolatedGitHooks(t)
	t.Setenv("EXO_HOME", t.TempDir())
	a, c, _, _ := mergeSetup(t)
	run := &policyRunner{host: host{a}}
	a.runners[c.Agent] = run
	send := func() {
		t.Helper()
		if _, err := a.Send(c.ID, Reply{Text: "Continue"}); err != run.err {
			t.Fatalf("send returned %v, want %v", err, run.err)
		}
		if run.err == nil {
			a.event(c.ID, Event{Kind: "end"})
		}
		eventually(t, "turn saved", func() bool {
			_, busy := a.finishing.Load(c.ID)
			return !busy
		})
	}

	write(t, c.Worktree, "exo.json", `{"readme_max_lines":81}`)
	send()
	if run.text != "Continue" || !strings.Contains(run.prompt, "at most 81 lines") ||
		!strings.Contains(run.prompt, "consult the applicable README") {
		t.Fatalf("initial prompt %q, message %q", run.prompt, run.text)
	}
	briefing := run.prompt
	if err := a.loadChats(); err != nil {
		t.Fatal(err)
	}
	send()
	if run.text != "Continue" || run.prompt != briefing {
		t.Fatalf("unchanged resume repeated guidance: %q", run.text)
	}

	write(t, c.Worktree, "exo.json", `{"readme_max_lines":82}`)
	run.err = errors.New("rejected turn")
	send()
	update := run.text
	if !strings.Contains(update, "at most 82 lines") || !strings.HasSuffix(update, "Continue") {
		t.Fatalf("missing updated policy: %q", update)
	}
	run.err = nil
	send()
	if run.text != update || run.prompt != briefing {
		t.Fatalf("retry lost the policy update: %q", run.text)
	}
	send()
	if run.text != "Continue" {
		t.Fatalf("accepted update repeated: %q", run.text)
	}
}

func TestPolicySaveFailureRetainsContainerPolicy(t *testing.T) {
	t.Setenv("EXO_HOME", t.TempDir())
	p := Project{Slug: "p"}
	home := filepath.Join(sandboxDir(), "existing-chat", "projects.json")
	if err := jsonfile.Write(home, []Project{p}); err != nil {
		t.Fatal(err)
	}
	// Make the authoritative write fail after the container copy was refreshed.
	if err := os.Mkdir(filepath.Join(exoHome(), "projects.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	a := &App{projects: []Project{p}, hub: &Hub{}}
	if err := a.SetCheckPolicy("p", CheckPolicy{Disabled: []string{"lint"}}); err == nil {
		t.Fatal("ignored policy save failure")
	}
	var projects []Project
	if err := jsonfile.Read(home, &projects); err != nil {
		t.Fatal(err)
	}
	if !projects[0].CheckPolicy.enabled("lint") || !a.projects[0].CheckPolicy.enabled("lint") {
		t.Fatal("failed save changed active or container policy")
	}
}
