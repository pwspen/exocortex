// exo is a local web app for running coding agents across your repos. See
// README.md.
package app

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"exocortex/agent"
	"exocortex/internal/deps"
)

// newApp loads state and assembles dependencies without creating workspaces or
// installing hooks. Commands provision repositories explicitly.
func newApp() (*App, error) {
	cfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	ps, err := loadProjects()
	if err != nil {
		return nil, err
	}
	a := &App{cfg: cfg, projects: ps, chats: map[string]*Chat{}, msgs: map[string][]Msg{}, checks: map[string]*CheckResult{}, reports: map[string]*CheckResult{}, boot: nowMs(),
		hub: &Hub{}, deps: deps.New(filepath.Join(exoHome(), "cache", "deps.json")), serviceManager: systemdManager{}}
	state := loadQuota()
	a.quota, a.pacing = state.Quota, state.Pacing
	a.loc = newLOCIndex(filepath.Join(exoHome(), "cache", "loc.json"), a.ensureSCC)
	a.coverage = newCoverageIndex(filepath.Join(exoHome(), "cache", "coverage.json"))
	a.sandboxes = newSandboxes()
	a.runners = agent.New(host{a})
	return a, nil
}

const usage = `exo: run coding agents across your repos from a local website

  exo preview snapshot|serve    capture or preview this repository
  exo serve                     start the app
  exo status                    check the running exo: service, port, API, recent logs
  exo restart [backend|frontend]
                                rebuild exo's own repo and restart the running exo;
                                a backend restart stops every running agent
  exo open [--remote]           sign this machine's browser in to exo, or print the
                                phone's sign-in link and QR code for the public host
  exo add <path>                add a repo, or a folder inside one
  exo new <name> [--github]     start an empty repo in the first scan folder and add it,
                                optionally as a private GitHub repo that syncs
  exo publish <project> [name] [--public]
                                create a GitHub repo of yours from a project whose
                                repo has no origin, private unless --public, and sync it
  exo projects                  list projects
  exo check [--format]          run the checks for the current directory
  exo plot                      draw loc.svg for the current project
  exo backup <dir>              write everything exo holds into a new folder under dir
  exo restore <bundle> [--repos <dir>]
                                unpack a backup into this empty home, placing repos under dir
`

// Main dispatches the exo command using the process arguments and environment.
func Main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		fmt.Print(usage)
		return
	}
	if os.Args[1] == "commit-message" && len(os.Args) == 3 {
		if err := commitMessage(os.Args[2]); err != nil {
			log.Fatal(err)
		}
		return
	}
	// Runs on every agent file access, so it skips all app setup.
	if os.Args[1] == "readme-hook" && len(os.Args) == 3 {
		readmeHook(os.Args[2])
		return
	}
	if os.Args[1] == "stop-hook" && len(os.Args) == 3 {
		stopHook(os.Args[2])
		return
	}
	// Loads only the config, so it still works when app state is what broke.
	if os.Args[1] == "status" {
		if err := statusCommand(); err != nil {
			log.Fatal("exo: ", err)
		}
		return
	}
	if os.Args[1] == "playwright-mcp" && len(os.Args) == 6 {
		if err := playwrightMCP(os.Args[2], os.Args[3], os.Args[4], os.Args[5]); err != nil {
			log.Fatal(err)
		}
		return
	}
	index := clearGitEnv()
	// Restores into a home with no config yet, so it runs before the app loads one.
	if os.Args[1] == "restore" {
		if len(os.Args) < 3 {
			log.Fatal("usage: exo restore <bundle> [--repos <dir>]")
		}
		repos := ""
		if i := slices.Index(os.Args, "--repos"); i > 0 && i+1 < len(os.Args) {
			repos = os.Args[i+1]
		}
		if err := restore(os.Args[2], repos); err != nil {
			log.Fatal("exo: ", err)
		}
		return
	}
	if os.Args[1] == "preview" {
		if err := previewCommand(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	// Run by exo inside a chat's sandbox. See commands.go.
	if os.Args[1] == "command" {
		err := commandCLI(os.Args[2:])
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.ExitCode())
		}
		if err != nil {
			log.Fatal("exo: ", err)
		}
		return
	}
	switch os.Args[1] {
	case "add", "new", "backup", "restart":
		if linkedDevice() {
			log.Fatal("exo: run this command on Home")
		}
	}
	a, err := newApp()
	if err != nil {
		log.Fatal("exo: ", err)
	}
	defer a.closeHistory()
	args := os.Args[2:]
	switch os.Args[1] {
	case "serve":
		l, lerr := a.listen()
		if lerr != nil {
			log.Fatal("exo: ", lerr)
		}
		if r, ok := readRetired(); ok && !r.Clean && r.Nonce != "" {
			if err := cleanRetired(); err != nil {
				log.Fatal("exo: retiring Home: ", err)
			}
			a, err = newApp()
			if err != nil {
				log.Fatal("exo: ", err)
			}
		}
		// Secrets, tokens and transcripts live here, so only this account may look.
		if err := os.Chmod(exoHome(), 0o700); err != nil {
			log.Printf("exo: %v", err)
		}
		a.joinTailnet()
		if a.role == roleIdle {
			err = a.serveIdle(l)
			break
		}
		if _, err := apiToken(); err != nil {
			log.Fatal("exo: ", err)
		}
		log.Print("exo: run exo open to sign a browser in")
		for _, p := range a.projects {
			if err := prepareRepo(p.Repo); err != nil {
				log.Printf("exo: %s: %v", p.Name, err)
			}
		}
		if err := a.prepareChats(); err != nil {
			log.Fatal("exo: ", err)
		}
		if err := a.loadChats(); err != nil {
			log.Fatal(err)
		}
		go a.sweepSandboxes()
		go a.prebuildImages()
		a.startRestarts()
		a.startExpiry()
		go a.dispatchLoop()
		a.startSync()
		a.startRunPod()
		err = a.serve(l)
	case "add":
		if len(args) == 0 {
			log.Fatal("usage: exo add <path>")
		}
		var p Project
		if p, err = a.AddProject(args[0], AddOptions{}); err == nil {
			fmt.Printf("%s\t%s\n", p.Slug, p.Dir())
		}
	case "new":
		if len(args) == 0 {
			log.Fatal("usage: exo new <name> [--github]")
		}
		var p Project
		if p, err = a.CreateProject(args[0], slices.Contains(args, "--github")); err == nil {
			fmt.Printf("%s\t%s\n", p.Slug, p.Dir())
		}
	case "publish":
		names := slices.DeleteFunc(slices.Clone(args), func(s string) bool { return strings.HasPrefix(s, "--") })
		if len(names) == 0 || len(names) > 2 {
			log.Fatal("usage: exo publish <project> [name] [--public]")
		}
		names = append(names, "")
		var p Project
		if p, err = a.Publish(names[0], names[1], slices.Contains(args, "--public")); err == nil {
			fmt.Printf("%s\tsyncing with GitHub\n", p.Slug)
		}
	case "open":
		if slices.Contains(args, "--remote") {
			if linkedDevice() {
				log.Fatal("exo: run exo open --remote on Home")
			}
			err = a.openRemote(a.cfg.PublicHost)
		} else {
			err = openCommand(a.cfg.Listen)
		}
	case "projects":
		for _, p := range a.projects {
			fmt.Printf("%s\t%s\n", p.Slug, p.Dir())
		}
	// Run by exo inside a chat's container. See sandbox.go.
	case "sandbox-check":
		err = a.sandboxCheckCommand(args)
	case "sandbox-setup":
		if len(args) == 1 {
			fmt.Print(a.setupWorktree(args[0]))
		}
	case "check":
		if i := slices.Index(args, "--message"); i >= 0 && i+1 < len(args) {
			err = a.messageCommand(args[i+1], index)
			break
		}
		err = a.checkCommand(slices.Contains(args, "--format"), slices.Contains(args, "--hook"), index)
	case "plot":
		err = a.plotCommand()
	case "backup":
		if len(args) == 0 {
			log.Fatal("usage: exo backup <dir>")
		}
		var out string
		if out, err = a.backup(args[0]); err == nil {
			fmt.Println(out)
		}
	case "restart":
		err = a.restartCommand(args)
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
	if err != nil {
		log.Fatal("exo: ", err)
	}
}

// projectsHere finds the registered projects that a directory belongs to.
func (a *App) projectsHere(dir string) ([]Project, string, error) {
	repo, err := repoRoot(dir)
	if err != nil {
		return nil, "", err
	}
	top, err := gitLine(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, "", err
	}
	var out []Project
	for _, p := range a.projects {
		if p.Repo == repo {
			out = append(out, p)
		}
	}
	return out, top, nil
}

// checkCommand backs both `exo check` and the pre-commit hook. The hook covers
// only projects with staged files, so a monorepo commit checks what it touches.
func (a *App) checkCommand(format, hook bool, index string) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	ps, top, err := a.projectsHere(wd)
	if err != nil {
		return err
	}
	staged := ""
	if hook {
		staged, err = gitEnvRaw(top, indexEnv(index), "diff", "--cached", "--no-renames", "--name-only", "-z", "--")
		if err != nil {
			return err
		}
		// git runs the hook even for an empty commit, which it then refuses.
		if staged == "" {
			return nil
		}
	}
	failed := false
	var touched []Project
	for _, p := range ps {
		prefix := ""
		if p.Path != "." {
			prefix = p.Path + "/"
		}
		if hook && !slices.ContainsFunc(nulPaths(staged), func(f string) bool { return strings.HasPrefix(f, prefix) }) {
			continue
		}
		touched = append(touched, p)
		var stagedIndex *string
		if hook {
			stagedIndex = &index
		}
		res := a.runProjectChecks(p, filepath.Join(top, p.Path), format, false, stagedIndex)
		a.keepCoverage(p, filepath.Join(top, p.Path), stagedIndex, &res)
		for _, s := range res.Steps {
			if !s.OK {
				failed = true
				fmt.Printf("✕ %s %s %s\n%s\n", p.Name, s.Lang, s.Step, s.Output)
			} else if !hook && s.Skipped {
				fmt.Printf("– %s %s %s (skipped)\n", p.Name, s.Lang, s.Step)
			} else if !hook {
				fmt.Printf("✓ %s %s %s\n", p.Name, s.Lang, s.Step)
			}
		}
	}
	if failed {
		os.Exit(1)
	}
	if hook {
		for _, p := range touched {
			// A plot problem shouldn't stop a commit that passed its checks.
			if err := a.plotOnCommit(p, top, index); err != nil {
				fmt.Fprintf(os.Stderr, "exo: LOC plot for %s: %v\n", p.Name, err)
			}
		}
	}
	return nil
}

// indexEnv points git at the index a hook was given.
func indexEnv(index string) []string {
	if index == "" {
		return nil
	}
	return []string{"GIT_INDEX_FILE=" + index}
}

// plotCommand draws the plot for the current folder's projects, counting any
// history not counted yet, for a repo that only just opted in. It leaves the
// file for the next commit to pick up.
func (a *App) plotCommand() error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	ps, top, err := a.projectsHere(wd)
	if err != nil {
		return err
	}
	for _, p := range ps {
		dir := filepath.Join(top, p.Path)
		if !strings.HasPrefix(wd+"/", dir+"/") {
			continue
		}
		if !wantsPlot(dir) {
			fmt.Printf("%s: add ![Lines of code](%s) to its README first\n", p.Name, plotFile)
			continue
		}
		sha, err := gitLine(top, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		h, err := a.loc.History(p, sha)
		if err != nil {
			return err
		}
		if len(h.missing) > 0 {
			fmt.Printf("%s: counting %d commits\n", p.Name, len(h.missing))
			if err := a.loc.Fill(p.Repo, h.missing); err != nil {
				return err
			}
			if h, err = a.loc.History(p, sha); err != nil {
				return err
			}
		}
		if _, err := writePlot(p, dir, h.points); err != nil {
			return err
		}
		fmt.Println(filepath.Join(dir, plotFile))
	}
	return nil
}
