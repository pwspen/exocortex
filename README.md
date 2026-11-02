# exo

A local website for running coding agents across your repos. Add repos, start chats inside them,
and see what needs you in one queue.

```bash
make                  # builds the UI and the Go binary
./exo add ~/projects/my-repo
./exo serve           # http://127.0.0.1:7777
```

You need Go and Node to build. To run agents you need [Claude Code](https://code.claude.com),
[OpenCode](https://opencode.ai), or both. The checks use `uv` for Python and `rustup` tools for Rust
when a repo has those languages.

## How it works

**Projects.** A project is a repo plus a path, so one repo per project and a monorepo work the same
way. Add a whole repo, a folder inside one, or use `--monorepo` to add each top-level folder.
Chats only start inside a project.

**Chats.** Each chat gets its own worktree on a branch `exo/chat/<id>`, so agents never collide.
**Merge** formats, commits, rebases onto the base branch, runs the checks and fast-forwards. If
anything fails, the base branch doesn't move. **Close** removes the worktree and keeps the branch.

**Roster.** 2 to 5 slots, edited on the **Models** page and applied as soon as you save. Each slot
names an agent and a model, the first slot is the default, and open chats keep the model they started
with. The agent decides the login:

| agent | login |
|---|---|
| `claude` | Your Claude Code sign-in (subscription or API key). exo runs the unmodified binary and never touches credentials. |
| `opencode` | Whatever `opencode auth login` holds: API keys for any provider, and other logins it supports. |

Local models go through OpenCode: register them as a provider in OpenCode's config, restart its
server, and they appear in the model list. The Models page also sets one subagent model for all
Claude Code chats, passed per process so your global Claude settings stay untouched.

**Attention.** The home page is one queue across all projects: blocked agents, then failures, then
finished work you haven't seen. Press `1`–`9` to jump to a project and `0` for the queue.

**Languages.** Every language needs a formatter, a linter and a type checker. exo picks them:

| language | format | lint | types |
|---|---|---|---|
| Go | gofmt | go vet | go build |
| Python | ruff | ruff | pyright |
| TypeScript, JavaScript | Biome | Biome | tsc |
| Rust | rustfmt | clippy | cargo check |

They run after every agent turn, in a pre-commit hook and before every merge. A file in any other
language fails the check unless it matches the exempt list, which covers docs, config, shell, SQL,
HTML and CSS by default. Repos extend it in `exo.json`:

```json
{
  "exempt": ["*.zig", "experiments/"],
  "allow_deps": [{ "name": "left-pad", "version": "9.9.9", "reason": "CVE fix, can't wait" }],
  "site": "site"
}
```

**Dependencies.** Every locked version, including transitive ones, must be at least 7 days old. exo
reads `package-lock.json`, `go.mod`, `uv.lock` and `Cargo.lock` and asks each registry for the
publish date. `allow_deps` is the only exception, and it needs a reason. Install scripts stay off.

**LOC.** Counted per commit from git, per project. Tests, blank lines, vendored and generated code
don't count, and neither do prose or config. To mark something else, use `linguist-vendored` or
`linguist-generated` in `.gitattributes`. Results are cached by blob, so history backfills on its
own when you add a repo.

**Logs.** Chats live on a separate `exo/logs` branch, checked out at `.exo/logs`, so they never touch
your code, diffs or LOC. Each chat has `chat.json`, `messages.jsonl`, `images/`, and `raw/` with the
agent's own transcript for resuming. Everything except images passes through secret redaction before
it's written. exo never pushes this branch.

**Hosted pages.** A project's `site/` folder is served at `http://<project>.localhost:<port>/`. That's
a separate origin from the app on purpose: pages an agent wrote must not be able to reach the API
that approves its actions. The API refuses other origins and hostnames.

## Code

| file | what |
|---|---|
| `chat.go` | chats, events, attention, merge |
| `claude.go`, `opencode.go` | agent adapters behind the `Runner` interface |
| `check.go` | language registry, checks, worktree setup |
| `deps.go` | dependency age rule |
| `loc.go` | LOC per commit, what counts as code |
| `logs.go`, `redact.go` | logs branch, transcripts, secret redaction |
| `git.go` | worktrees, merging, the pre-commit hook |
| `server.go` | HTTP API, origin boundary, hosted pages |
| `web/src/` | the UI: Preact and TypeScript, embedded in the binary |

See [NOTES.md](NOTES.md) for what's deferred and why.
