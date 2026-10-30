# exo

A folder tree as the shared brain for you and your agents. Every folder is a
node; chats, notes, code, metrics and forks all live as plain files in one git
repo. Agents run in [OpenCode](https://opencode.ai) (MIT); exo is the
coordinator and the views on top.

```
exo.toml               shared settings: model roster, peers, view defaults
AGENTS.md / CLAUDE.md  conventions every agent reads (Claude Code too)
<node>/README.md       what this node is (required once it has files)
<node>/node.toml       id (stable across moves), check, format, metric.*, roster
<node>/IDEAS.md        bullets shown on the new-chat screen
<node>/.chats/<machine>/<session>.jsonl   finished chats; each message has time + model
<node>/.metrics/<machine>.jsonl           recorded metrics (append-only)
.exo/                  per-machine state, gitignored: fork registry, worktrees, local.toml
```

Files are split per machine (`.chats/<machine>/`, `.metrics/<machine>.jsonl`)
so two machines never edit the same file, and git merges stay conflict-free.
Nothing derived (LOC, recency, rollups) is ever written down: it's all computed
on read from the files and `git log`. Because the logic lives only in code,
changing it never requires migrating data.

## Run it

```bash
brew install go opencode     # opencode: `opencode auth login` for your providers
go build -o exo . && mv exo /usr/local/bin/
exo init ~/cortex            # git repo + exo.toml + AGENTS.md
cd ~/cortex && exo serve     # http://127.0.0.1:7777
```

`exo serve` starts its own `opencode serve` on 127.0.0.1:4097 and stops it on
exit. Point it at an existing server instead with `opencode_url` and
`opencode_password` in `.exo/local.toml`.

### Keys

`n` new chat · `⌘K` or `/` jump to any node (fuzzy) · `1`–`5` views · `Esc` close panel.

## The pieces

**Roster.** `roster` in exo.toml is 2–5 `provider/model` strings, cheapest
first, from any provider OpenCode supports. You pick a *position* ("1 cheap"
… "4 best"), never a model, so you can swap models without retraining your
habits. A node can set its default with `roster = 3` in node.toml, and that
default is inherited by everything below it. The autosort classifier always
uses slot 1.

**Chats.** New chat (`n`) has an *Ephemeral* toggle (never written to the tree)
and an *Autosort* toggle. With Autosort on, the cheapest model files the
message under the best node at or below the current one, seeing only that
subtree. It can answer "UP", which bounces the chat one level toward the root.
Images can be attached by button, paste or drop. When an agent asks a question
or needs a permission, a card appears above the composer.

**Highlight to fork.** Select any text in a chat and a box pops up. Type the
follow-up and press Enter. OpenCode forks the session right after that message,
so the full context carries over, and your highlight is quoted. Tick *Isolate
code* to also create a git fork (branch + worktree) and move the new session
into it. Agents in different forks never share a working directory.

**Forks** are hierarchical, like folders: `auth` → `auth.v2` → `auth.v2.fast`.
Branch `exo/<name>` lives in worktree `.exo/wt/<name>`. A fork merges only into
its parent, so merges flow up one level at a time. A parent can't merge while
it has open children. There are two kinds:
- *variant*: alternatives. Merging one rejects its open siblings ("lost to X"),
  but their history stays browsable.
- *feature*: everything merges up.

`exo merge` (or the button) is the merge queue. It's serialized by a lock, and
runs these steps in order:
1. Run `format`.
2. Snapshot uncommitted work.
3. Rebase onto the parent.
4. Run `check`.
5. Run every `metric.*` command and record the results.
6. Fast-forward the parent.

If any step fails, the fork is marked `conflict` or `failed` with the log
attached, and the parent is never touched. Overlap warnings appear as soon as
two sibling forks touch the same file, not at merge time.

**Metrics.** Agents record a metric with `exo metric loss 0.031 --note "lr 3e-4"`,
and `metric.runtime = "python bench.py"` in node.toml records it on every merge.
Lines of code over time per folder comes free from `git log --numstat`. Charts
overlay main and each fork on one axis.

## Views

- **Front.** The hierarchy as a terraced city: each folder level is a plinth
  stacked on its parent, and leaves are towers. Tower height is recency
  (`exp(-age/τ)`), so only what's being worked on right now reaches the glass
  "now" grid overhead. A running agent shoots a beam through the grid, colored
  by machine, with ripples on the plane. Forks stand as wireframe towers
  colored by status, next to their node's "main line". Drag the scrubber or
  press ▶ to replay history: towers rise and sink as attention moves, and nodes
  appear when they were first touched. τ (1h … 1mo) sets how fast towers sink.
  Click a tower to select it, double-click to zoom into its subtree.
- **Blocks.** Nested squares to a configurable depth, colored by recency, LOC,
  or uncommitted changes (with counts). Click to select, double-click to zoom
  in, drag one block onto another to `git mv` it. Ids survive the move, and
  paths that forks are working under are locked.
- **Changes.** A tree diff between any two sides. A side is
  `REV[:path]`: `@` is the working tree and `@fork` is a fork's working tree.
  Working trees are snapshotted to git tree objects through a throwaway index,
  so one mechanism covers uncommitted changes, a node over time, fork vs. base,
  fork vs. fork, and two unrelated nodes (`HEAD:projects` vs `HEAD:research`).
  Directories roll up counts, and moves are shown as moves.
- **Forks.** The fork fan-out for the selected node, nested to any depth.
  Each fork shows ahead/behind, files touched, overlap warnings, its own
  metrics, commits and the merge log. **Compare variants** gives an N-way
  table against the shared base, where the same letter means identical content.
- **Metrics.** LOC history plus every recorded metric, one line per workspace.

## Many machines

Run `exo serve` on every machine (laptop, desktop, GPU box) with the same repo
cloned. Then:

1. List the peers in exo.toml under `[peer]`, e.g.
   `desktop = "http://desktop.tailnet.ts.net:7777"`.
2. Set `listen` to the machine's tailnet IP in `.exo/local.toml`.
3. Set the same `token` in each machine's `.exo/local.toml`.

Any exo proxies `/m/<machine>/…` to the others. One browser tab then sees
every machine's live agents (beams on the Front) and can start a chat on any
machine. Loopback requests need no token; everything else does. Code and chat
logs move between machines through git (push your `exo/*` branches to a
private remote).

## Claude Code

The tree is ordinary files, so Claude Code works in any node directly. It reads
`CLAUDE.md`, which imports `AGENTS.md`, and nested CLAUDE.md files give
per-node context. From there it can use the CLI: `exo metric`, `exo fork`,
`exo diff`, `exo merge`.

## Code

About 2,800 lines of Go with no dependencies beyond the standard library, plus
about 1,300 lines of JavaScript and one HTML file, with no build step. The UI is three ES modules
embedded in the binary (`EXO_UI_DIR=./ui exo serve` serves them from disk for
editing). three.js, marked and DOMPurify are loaded from jsDelivr at pinned
versions.

| file | what |
|---|---|
| `conf.go` | flat TOML subset, exo.toml + local.toml |
| `tree.go` | scanning, rollups, decay, git-derived history, metrics |
| `git.go` | forks, merge queue, tree diffs, N-way |
| `oc.go` | OpenCode process, event stream, chat export, fork, classify |
| `server.go` | HTTP API, OpenCode + peer proxies, token guard |
| `main.go` | CLI, `init`, node create/move |
| `ui/front.js` | the Time Front (three.js) |
| `ui/app.js` | views, panels, chat, highlight-to-fork, switcher |

## Not done yet

- Chat retention/GC (`retention_days`) and archiving merged/rejected chats.
- Per-fork and global spend budgets. Cost is already recorded per message.
- Commit ↔ chat links are implicit (fork worktree ↔ its sessions). There is no
  `Exo-Chat:` trailer yet.
- The chat view shows the latest 200 messages. The exported log has all of them.
- Peer proxying is implemented but has only been exercised on one machine.
- Human-only / human-first documents.
- The Front draws one mesh per node. Switch to instancing beyond a few thousand
  visible nodes.
