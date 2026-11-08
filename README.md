# exo
A local website for running coding agents across your repos, with one queue for what needs you.
Keep chats short, one per commit: long unrelated context and cache writes make agents worse and
costlier, so starting (**+** per project, or **⌥1–9**), closing and reopening chats are all one step.
```bash
make                  # builds the UI and the Go binary
./exo add ~/projects/my-repo
./exo serve           # http://127.0.0.1:7777; ./exo open signs a browser in
```
You need Go and Node to build, and [Claude Code](https://code.claude.com) or
[OpenCode](https://opencode.ai), or [Codex](https://developers.openai.com/codex/app-server) CLI 0.167+ to run agents. Checks use `uv` for Python and `rustup` for Rust.
To run it at login and restart it after a crash on macOS:
```bash
./setup-service.sh              # also updates it after a rebuild
./setup-service.sh --uninstall
```
Run that from a normal terminal: it records your PATH. Keys exported only in your shell won't reach it.
## What it does

- Start new repos, or import local or GitHub ones with a report first and a grace period for the rules.
- Chats use worktrees and checked merges, closing once read and idle. Auto picks by quota.
  Approval records retain the authorized scope on each chat. Proposal approval enters Build; completion returns to Think. Reopening merged chats uses the current base; closed chats retain their branch.
- Archive projects to hide them from navigation while retaining all state; reactivate from Overview. Queued work and chat expiry pause while archived.
- Think and Build share permission policies. One attention queue covers every project, including paid approvals; Command approval sets new chats' classifier default.
- Approve plans in chat with Do now or Save for later; the task queue resumes approved chats when quota permits. Post-merge suggestions open linked chats for unexplored ideas. Parallel agents defaults to 1; fractional targets duty-cycle an extra worker.
- Every language gets a formatter, linter and type checker, and locked dependencies must be a week old.
- Commit descriptions should grow roughly with log(added + deleted lines). After turns, commits of 100+ lines with fewer than 10 × log10(edits) words receive an advisory check warning; this never blocks a commit or requests an automatic rewrite.
- Tokens, API cost and agent-specific subscription limits are tracked per chat, with quota and budget gauges in the sidebar.
- LOC is tracked per commit, counting only code you wrote, and its chart can stay current in your README.
- Redacted transcripts live on a separate `exo/logs` branch and support resume.
- Agents get the READMEs above their folder, and a tray shows what each message adds, with token counts.
- exo's MCP server holds outside services' keys. Agents rent RunPod GPUs once you approve, over SSH.
- Repos can host their own pages, on a separate origin from the app, and agents see frontends headless.
- Dictation, decisions and small tasks each pick a provider in the browser, on the machine or in the cloud. All harnesses name chats through Small tasks; unnamed history is backfilled serially at startup.

See [GUIDE.md](GUIDE.md) for how each part works.

## Code

| file | what |
|---|---|
| `chat.go`, `approval.go`, `mode.go`, `followups.go`, `effort.go`, `routing.go` | chats, authorization, merge, follow-up ideas; modes and reasoning effort |
| `tasks.go` | persistent human task queue and deterministic fractional-concurrency scheduler |
| `agent/`, `host.go` | agent adapters (Claude Code, OpenCode, Codex) behind `Runner`, and the `Host` they call back into |
| `mcp.go`, `look.go`, `gateway.go`, `runpod.go` | exo's MCP server with `propose`, `ask`, `look`, and RunPod GPUs over SSH under per-tool policies |
| `allowlist.go`, `allowlist.json` | commands agents run without asking |
| `usage.go`, `flows.go`, `adapters.go` | tokens, cost and quota per turn; dictation, decisions and small tasks, by provider and protocol |
| `check.go`, `deps.go` | language registry, checks, worktree setup; dependency age rule |
| `loc.go`, `plot.go`, `graph.go` | LOC per commit, what counts as code, the `loc.svg` chart, branch lanes |
| `readme.go`, `context.go` | README rules and stack, stale warnings, the context tray and file map |
| `logs.go`, `redact.go`, `search.go` | logs branch, transcripts, secret redaction; keyword search over ended chats |
| `import.go`, `git.go` | import report, GitHub clone; worktrees, merging, the pre-commit hook |
| `settings.go`, `fields/` | flat settings sections, drawn from field descriptors and checked against them |
| `server.go`, `auth.go`, `sandbox.go`, `podman.go` | HTTP API, hosted pages, sign-in and MCP tokens; chats on the host or in a Podman container each |
| `web/src/` | the UI: Preact and TypeScript, embedded in the binary |

See [NOTES.md](NOTES.md) for deferred work. `exo preview snapshot` refreshes this repo’s private `.exo/preview.json` (never commit it; excludes credentials, settings, sessions and attachments). `exo preview serve` seeds it on first use and serves read-only display data over an independent clone, with tasks paused and no background workers. The repo’s headless `look` preview uses this automatically.

Agent Markdown images inside a chat worktree are captured into its saved image store; reads reject
paths and symlinks outside that worktree. Supported raster images are limited to 20 MiB each.
