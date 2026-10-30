package main

import (
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const usage = `exo — a folder tree as the shared brain for you and your agents

  exo init [dir]                     make dir an exo root (git repo + exo.toml)
  exo serve [--listen addr]          run UI + API + OpenCode for this machine
  exo tree                           print the tree with LOC / chats / recency
  exo new <path> [description]       create a node (folder + README + node.toml)
  exo fork <name> [--kind variant|feature] [--note text]
                                     fork the node you are in (inside a fork: a child fork)
  exo forks                          list forks and their state
  exo merge <fork> [--force]         rebase -> check -> measure -> fast-forward parent
  exo reject <fork> [reason]         mark a variant as lost (keeps its history)
  exo drop <fork>                    delete a fork's worktree and branch
  exo metric <name> <value> [--note text]   record a metric for the current node
  exo measure                        run the node's metric.* commands
  exo diff [A] [B]                   tree diff; sides are REV[:path], @ = worktree, @fork
`

func main() {
	log.SetFlags(log.Ltime)
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	if cmd == "init" {
		dir := "."
		if len(args) > 0 {
			dir = args[0]
		}
		die(initRoot(dir))
		return
	}
	cwd, _ := os.Getwd()
	root, err := findRoot(cwd)
	die(err)
	a := newApp(loadConfig(root))
	ws, p := parseKey(a.dirKey(cwd))

	switch cmd {
	case "serve":
		fs := flag.NewFlagSet("serve", flag.ExitOnError)
		listen := fs.String("listen", a.cfg.Listen, "address (use your tailnet IP for peers)")
		fs.Parse(args)
		a.oc, err = startOC(a.cfg)
		die(err)
		defer a.oc.Stop()
		go a.watchEvents()
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
		go func() { <-sig; a.oc.Stop(); os.Exit(0) }()
		log.Printf("exo %s serving %s on http://%s (opencode %s)", a.cfg.Machine, root, *listen, a.oc.url)
		die(http.ListenAndServe(*listen, a.routes()))
	case "tree":
		printTree(a.Tree(), 0, time.Now())
	case "new":
		if len(args) < 1 {
			die(fmt.Errorf("usage: exo new <path> [description]"))
		}
		parent, name := path.Split(strings.Trim(filepath.ToSlash(args[0]), "/"))
		k, err := a.NewNode(nodeKey(ws, path.Join(p, parent)), name, strings.Join(args[1:], " "))
		die(err)
		fmt.Println("created", k)
	case "fork":
		fs := flag.NewFlagSet("fork", flag.ExitOnError)
		kind := fs.String("kind", "feature", "variant (pick one) or feature (combine)")
		note := fs.String("note", "", "what this fork is for")
		name, rest := firstArg(args)
		fs.Parse(rest)
		f, err := a.CreateFork(p, ws, name, *kind, *note)
		die(err)
		fmt.Printf("fork %s (%s) of %s from %s\n  cd %s\n", f.Name, f.Kind, nonEmpty(f.Node, "."), f.ParentBranch(), filepath.Join(a.wsDir(f.Name), f.Node))
	case "forks":
		for _, s := range a.ForkStatuses() {
			indent := strings.Repeat("  ", strings.Count(s.Name, "."))
			fmt.Printf("%s%-20s %-8s %-9s +%d/-%d  %d files  %s\n", indent, s.Name, s.Kind, s.Status, s.Ahead, s.Behind, len(s.Touched), s.Reason)
			for other, files := range s.Overlaps {
				fmt.Printf("%s  ! overlaps %s on %d files\n", indent, other, len(files))
			}
		}
	case "merge":
		name, rest := firstArg(args)
		f, err := a.Merge(name, len(rest) > 0 && rest[0] == "--force")
		if err != nil {
			fmt.Fprintln(os.Stderr, f.CheckLog)
		}
		die(err)
		fmt.Printf("merged %s into %s at %.10s\n", f.Name, f.MergedInto, f.MergedCommit)
	case "reject":
		name, rest := firstArg(args)
		die(a.Reject(name, strings.Join(rest, " ")))
	case "drop":
		name, _ := firstArg(args)
		die(a.Drop(name))
	case "metric":
		fs := flag.NewFlagSet("metric", flag.ExitOnError)
		note := fs.String("note", "", "")
		if len(args) < 2 {
			die(fmt.Errorf("usage: exo metric <name> <value> [--note text]"))
		}
		fs.Parse(args[2:])
		v, err := strconv.ParseFloat(args[1], 64)
		die(err)
		die(recordMetric(cwd, a.cfg.Machine, Metric{Name: args[0], Value: v, Note: *note, By: "cli"}))
	case "measure":
		for k, v := range a.Measure(cwd) {
			fmt.Printf("%s = %g\n", k, v)
		}
	case "diff":
		sa, sb := "HEAD", "@"
		if len(args) > 0 {
			sa = args[0]
		}
		if len(args) > 1 {
			sb = args[1]
		}
		_, _, entries, err := a.Diff(sa, sb)
		die(err)
		for _, e := range entries {
			from := ""
			if e.Old != "" {
				from = e.Old + " -> "
			}
			fmt.Printf("%s %s%s  +%d -%d\n", e.Status, from, e.Path, e.Add, e.Del)
		}
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
}

func firstArg(args []string) (string, []string) {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		die(fmt.Errorf("missing name"))
	}
	return args[0], args[1:]
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "exo:", err)
		os.Exit(1)
	}
}

func newID() string {
	b := make([]byte, 5)
	rand.Read(b)
	return "n_" + hex.EncodeToString(b)
}

func printTree(n *Node, depth int, now time.Time) {
	if n.Inactive {
		return
	}
	age := "never"
	if n.Last > 0 {
		age = now.Sub(time.UnixMilli(n.Last)).Round(time.Minute).String()
	}
	fmt.Printf("%s%-*s %7d loc %4d chats  %s\n", strings.Repeat("  ", depth), 32-2*depth, n.Name, n.LOC, n.Chats, age)
	for _, c := range n.Children {
		printTree(c, depth+1, now)
	}
}

// NewNode creates parent/name with a README and a node.toml carrying a
// stable id (paths change when things move; ids do not).
func (a *App) NewNode(parentKey, name, desc string) (string, error) {
	name = strings.Trim(name, "/ ")
	if name == "" || strings.ContainsAny(name, `\:`) || strings.HasPrefix(name, ".") {
		return "", fmt.Errorf("bad node name %q", name)
	}
	ws, p := parseKey(parentKey)
	child := strings.Trim(path.Join(p, name), "/")
	dir := a.keyDir(nodeKey(ws, child))
	if _, err := os.Stat(dir); err == nil {
		return "", fmt.Errorf("%s exists", child)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if desc == "" {
		desc = "(describe this node)"
	}
	os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+name+"\n\n"+desc+"\n"), 0o644)
	writeTOML(filepath.Join(dir, "node.toml"), TOML{"id": newID(), "created": time.Now().Format(time.RFC3339)})
	a.invalidate()
	return nodeKey(ws, child), nil
}

// MoveNode git-mvs a node into another one. Identity survives in node.toml.
func (a *App) MoveNode(key, into string) (string, error) {
	ws, p := parseKey(key)
	ws2, p2 := parseKey(into)
	if ws != ws2 {
		return "", fmt.Errorf("cannot move across workspaces")
	}
	if p == "" || p2 == p || strings.HasPrefix(p2+"/", p+"/") {
		return "", fmt.Errorf("cannot move %s into itself", key)
	}
	for _, f := range a.Forks() {
		if (f.Node == p || strings.HasPrefix(f.Node, p+"/")) && f.Status == "open" {
			return "", fmt.Errorf("fork %s is working under %s; merge or drop it first", f.Name, p)
		}
	}
	dest := path.Join(p2, path.Base(p))
	if _, err := git(a.wsDir(ws), "mv", p, dest); err != nil {
		if err := os.Rename(a.keyDir(key), a.keyDir(nodeKey(ws, dest))); err != nil {
			return "", err
		}
	}
	a.invalidate()
	return nodeKey(ws, dest), nil
}

func initRoot(dir string) error {
	dir, _ = filepath.Abs(dir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	write := func(name, body string) {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err != nil {
			os.WriteFile(p, []byte(body), 0o644)
		}
	}
	write("exo.toml", defaultExoTOML)
	write(".gitignore", ".exo/\n")
	write("README.md", "# "+filepath.Base(dir)+"\n\nRoot of an exo tree. Each folder is a node; its README says what it is.\n")
	write("AGENTS.md", agentsMD)
	write("CLAUDE.md", "@AGENTS.md\n")
	write("IDEAS.md", "# Ideas\n\n- Sketch the top level of this tree\n")
	if _, err := os.Stat(filepath.Join(dir, "node.toml")); err != nil {
		writeTOML(filepath.Join(dir, "node.toml"), TOML{"id": newID(), "created": time.Now().Format(time.RFC3339)})
	}
	os.MkdirAll(filepath.Join(dir, ".exo"), 0o755)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if _, err := git(dir, "init", "-q", "-b", "main"); err != nil {
			return err
		}
	}
	if _, err := git(dir, "rev-parse", "HEAD"); err != nil {
		git(dir, "add", "-A")
		if _, err := git(dir, "commit", "-q", "-m", "exo: init"); err != nil {
			return err
		}
	}
	fmt.Printf("exo root ready at %s\n  edit exo.toml (roster, peers), then: cd %s && exo serve\n", dir, dir)
	return nil
}

const defaultExoTOML = `# Shared settings for this exo tree (committed). Per-machine settings
# (machine name, listen address, token) go in .exo/local.toml.

# Model roster, cheapest/fastest first. "provider/model" as OpenCode names it
# (see "opencode models"). Any provider OpenCode supports works. 2-5 slots.
roster = ["openrouter/deepseek/deepseek-v4.1-flash", "openrouter/anthropic/claude-haiku-5.5", "openrouter/anthropic/claude-sonnet-5.5", "openrouter/anthropic/claude-opus-5.5"]
roster_names = ["cheap", "fast", "strong", "best"]

# A node goes inactive (hidden from views) below this many new chats per week,
# once it has also been idle for a week.
decay_per_week = 1

[view]
levels = 4   # tree levels drawn before detail fades
ideas = 5    # ideas shown on the new-chat screen

# Other machines running exo serve (reach them over Tailscale).
# [peer]
# desktop = "http://desktop.tailnet-name.ts.net:7777"
`

const agentsMD = `# Working in this tree

This repository is an exo tree. Every folder is a node.

- Every folder that has other files also has a README.md saying what it is. Keep it current.
- node.toml holds settings: id (never change it), roster (default model slot),
  check (command that must pass before merge), format (auto-formatter),
  metric.<name> (command whose last printed number is recorded).
- Record results with the CLI: exo metric <name> <value> [--note "..."]
- Put throwaway scripts in scratch/ (gitignored by convention); move a script
  to scripts/ only when it will be reused.
- If you are in .exo/wt/<fork>/..., you are in an isolated fork: commit freely.
  The human merges it with exo merge <fork>.
- Commit messages must make sense without the chat that produced them.
- If the request has nothing to do with this node, say so and stop instead of
  doing it here.
`
