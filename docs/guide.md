# How exo works

## Work

Agents use `queue` when a prerequisite displaces the original goal or you explicitly defer work.
Each request has a title and a self-contained abstract, linked to its source chat. It appears there
and on the project's Overview for **Approve** (optionally with a note), **Edit** or **Dismiss**. The tool saves the request immediately
and lets the agent continue within its existing approved scope; a request never authorizes work.

Plans use the same scope approval. **Do now** approves and starts in the current chat;
**Save for later** approves an item without parking the conversation. **Start** on approved queued
work opens a fresh chat with that approval. Editing the title or abstract requires fresh approval.
If quota prevents Do now, the approved work is saved for a later start when quota is available.
**Propose plans** requests concrete scope before any implementation is authorized.

The project's Overview lists unstarted work under **Queued**, one line each: requests to approve first, then
**Stalled** work (its execution chat closed without merging), approved work, and **Stale** work
whose source chat ended over two weeks ago. Done and dismissed work leaves the page. Set a daily harness share under **Automatic dispatch** in the project's Settings
to start approved Ready work automatically. Zero leaves starts manual.

Items live in the private SQLite history database. Existing queued approvals and execution links
are imported once; old follow-up suggestions become unapproved requests. Interrupted starts retain
their execution identity instead of silently dispatching a second chat. See [work behavior](../web/src/tasks/work.md).

## Using exo

**As an app.** To keep exo out of your browser tabs, install it: Chrome's Install app button in the
address bar, or Safari's File → Add to Dock. It gets its own window and Cmd-Tab entry, and its Dock
icon counts the chats that need you. Firefox can't install sites on macOS without the PWAsForFirefox
extension, and has no Dock badge. In Chrome, the chevron in the app's title bar hides it, letting
exo use the full window height, with the window controls drawn over the page.

**Importing.** The Projects page, at the foot of the sidebar, accepts a local path, a folder inside a repo, or a GitHub repo, which `gh`
clones into your first `scan_dirs` folder. Before anything is set up, a report shows languages,
missing tools, an existing pre-commit hook and what fails today. Inspecting runs the checks without
formatting, so tracked files stay as they are, though tools may leave ignored caches like
`.ruff_cache`. The base defaults to the repo's default branch, not whatever is checked out.

**New projects.** The same page (or `exo new <name>`) starts an empty repo in your first `scan_dirs`
folder, with a README on `main` as its first commit, and adds it. Tick **Also create a private GitHub
repo** (or pass `--github`) and `gh` creates `<you>/<name>`, pushes the first commit and turns sync on.
The tick is remembered in that browser.

**Publishing.** A project whose repo has no `origin` shows **Publish to GitHub** on its page, with a
name that defaults to the repo folder's (or run `exo publish <project> [name] [--public]`). `gh`
creates `<you>/<name>`, private unless **Public** is on, exo pushes the base and turns sync on. Public
follows Push's rule: it needs an author email under **Commits** and refuses while any base commit is
by another email. If the first push fails the repo still exists and sync shows what's left to send.

**GitHub sync.** The **Sync** switch on a project page keeps its base branch in step with `origin`. It
only turns on when `gh` reports origin as a repo owned by the signed-in account; it applies to
every project in that repo. Every five minutes, before a new chat starts and before a merge, exo
fetches and fast-forwards the base. After a merge it pushes. A failed push retries on the next round.
A private repo's `exo/chat/*` branches are mirrored to GitHub each round too, so a chat's work is off
this machine once it's committed and a restore elsewhere can clone it; origin's copies follow the
local ones, rebased or deleted.
Public repos never push on their own, chat branches included: the subtitle says how many commits aren't on GitHub yet and
**Push** sends them. Public sync needs an author email under **Commits**, and Push refuses while any
commit it would send is by another email, so it can't publish yours. exo asks GitHub for the
visibility every round, so a repo made public later stops pushing on its own; when it can't tell,
it treats the repo as public.
If the base and GitHub have both moved, sync pauses and the project's Overview gets a **Reconcile** item: start
it and a chat merges `origin/<base>` in, and sync resumes once that chat merges. The project subtitle
shows what's left to push or pull, or when it last matched; errors show above it.

Existing and new projects use the same check policy. Enabled checks block commits and merges on
failure. Turn individual checks off under **Checks & requirements** on the project page to relax
requirements for an existing repo. **Fix these** starts a chat with the current failures as its prompt.

**Projects.** A project is a repo plus a path. Add a whole repo or a folder inside one.
Chats only start inside a project.

**Goal.** Every project states what it is for in its README: the first paragraph after the title,
or the paragraph under a Goal, Purpose or Why heading. A folder project's own README comes first,
then the repo's. The Overview shows it at the top and says so when none is stated, and agents
already get the README at chat start, so the goal reaches every turn and its history is the file's.
For a repository whose README isn't yours to edit, **Goal** on the project's Settings holds a private
goal that reaches agents as a system prompt segment and never enters the repository.

**Chats.** Keep each chat to one line of work. A series of related commits in one chat is cheaper
than a fresh chat per commit, since later turns reuse the cached context instead of re-reading the
same files. Each turn re-sends the whole history, though, and once the prompt cache expires a reply
pays to write all of it again, and unrelated context makes the agent worse, so start a new chat for
unrelated work. That's why starting, closing, reopening and auto-closing are all one step. The **+**
next to each project in the sidebar, or **⌥1–9** from anywhere (even mid-draft), opens that
project's new-chat box with the cursor in it.

Startup and merge timings appear in the server log as `timing chat=… operation=… phase=… elapsed=…`.
Creation separates agent/effort selection, checkout, guidance and first send; send separates context,
recording, workspace state and agent startup. Setup and cleanup have separate totals because they
run in the background. Merge separates setup wait, formatting, snapshot, rebase, validation, plot,
base advancement and publication/persistence. Individual formatter, lint and type-check commands
also log their duration. Timings contain identifiers and phase names, without message contents.

Each chat gets its own worktree on a branch `exo/chat/<id>`, so agents never collide.
**Merge** formats, commits, rebases onto the base branch, runs the checks and fast-forwards, so the
base's history stays a line. Before rebasing, only formatters run; the complete checks validate the
rebased result once. When the result is the same committed tree, with the same check settings,
that the last turn's checks passed on, exo reuses those and skips both; only the commit checks run
again. Checks run outside the repository lock against a pinned base commit. If another
merge advances the base meanwhile, exo rebases and checks again, up to three attempts before asking
you to retry. A chat that already contains the base lands as it is. A rebase that
conflicts goes back to the agent with the conflicting files, told to rebase and resolve each stop,
or to squash its commits and rebase once if that gets long. exo turns rerere on for each repo by
creating its `rr-cache` folder, so a resolution is recorded and later rebases that hit the same
conflict finish without asking. Only a chat that merged the base by hand gets the base merged
instead, since rebasing would replay its commits alone and lose what that merge resolved. If anything
fails, the base branch doesn't move. A conflict, or checks that fail after rebasing, go to the agent to fix,
as a one-off implementing task if the chat was ideating, and Merge runs again once that turn ends
clean. Merge repair can restart failed or interrupted chats too. This shares the auto-fix limit.
Stopping the agent or writing to it cancels the retry. Other
failures, like local changes in the main checkout, are left for you. **Merge** lands the chat's
commits and leaves it open on its worktree, now at the base, so later turns can commit and merge
again. **Close** lands them too, then ends the chat and removes its worktree and branch; it's the same
Merge, failures and repair included, so a failed merge leaves the chat open with the error. A chat with
no commits past the base just closes, keeping its branch with any uncommitted work committed to it.
Closing a working chat with commits asks you to stop it or shelve it first. **Shelve** ends a chat
without merging: the worktree goes, the branch and its commits stay, and Reopen brings them back. It
asks to confirm when the chat changed something. Expired chats are shelved, never merged. Merging
completes the chat's approved work and its queued work item.
A project's **Merge every turn** switch, in its settings, merges for you as soon as a turn ends clean
with new commits: no proposal or question pending, nothing uncommitted. With it, **Close chats once
merged** closes the chat right after a turn's merge lands everything, unless a proposal or question
waits on you; Reopen it to follow up. Merging by hand never closes the chat.
Close's completion is published before background cleanup stops the agent and sandbox and removes
the worktree. **Reopen** waits for that cleanup, puts the worktree back on its branch and resumes
the same session.
A chat whose last reply you read but didn't answer closes on its own after `chat_lifetime_minutes`
(60 by default, 0 for never), set under Settings, Chats.

**Send codeword.** Typing, pasting or dictating the codeword into a message box sends the draft
without it, with its attachments, through the same checks as Enter. The default is `computer send
message`. Case, spacing and punctuation don't matter, so "Computer, send message." matches. Change
the prefix and phrase, or turn it off, under **Settings → Rules → Chats**; it's saved per browser.
exo has no speech code of its own: the system's dictation types into the box like a keyboard.

**Tool waterfall.** When the window is wide enough, the gutter left of a chat shows each tool call as
a bar on its message's time axis, like a browser's network tab, with its duration. Gaps are the model
thinking. Tool times are when exo saw the call and its result.
The rail on the right is pinned: it lists the chat's commits with lines added and removed, newest at
the bottom, and stays put while the messages scroll under it. Commits stay on the chat after it
merges.

**Roster.** 2 to 5 slots, edited under **Settings → Models → Agents** and saved as you change them. Each slot
names an agent and a model, and the first slot is the default. Open chats keep the model they started
with until you pick another in the side panel, between turns. The same agent resumes its session on the
new model; another agent starts a new session that re-reads the whole chat, without earlier tool
output. Each slot also wears an icon: a shape and a color, picked by clicking the slot's icon. The
shapes are circle, triangle, square, diamond, hexagon and star, each filled or outlined so related
models can share a shape, plus X, slash and plus; the colors are the palette's eight language colors.
No two slots share a shape, and picking one another slot wears swaps them; colors can repeat. A key at the
foot of the sidebar always pairs each icon with its slot name. A new chat's composer shows the slots
as these icons, with Auto as a half-filled ring; chat tiles and Overview work rows show the icon
alone, and a chat's side panel shows the icon with a picker of slot names. Slots saved without an icon or
color get the first free one, preferring the color their shape used to have. The agent decides the login:

| agent | login |
|---|---|
| `claude` | Your Claude Code sign-in (subscription or API key). exo runs the unmodified binary and never touches credentials. |
| `codex` | Your existing `codex login`, subscription or API. Requires CLI 0.167+; one app-server per active chat, here or in its container. |
| `pi` | Your pi login or API key; custom providers in models.json. Requires pi 1.4+. |

Local models go through pi: register a provider in pi's models.json and add a provider/model roster slot.
Check `pi --list-models` to confirm the identifier. Under the roster, each agent has a block of its own
settings: Claude Code's sets one subagent model for all its chats, passed per process so your global
Claude settings stay untouched. They're kept under `agents` in `config.json`.

The **Guide** and **Worker** roles each accept an ordered list of roster slots under the roster.
An empty list uses Auto. Exo tries configured slots in order, skipping harnesses with a known
exhausted quota. Guide selects the model when a project's guide is first created. Worker selects
the model when approved work starts from the queue. See [project Overview](../web/src/app/navigation.md)
for the guide.

**Context**, under Rules, shows everything exo tells agents, case by case: each role's system
prompt, what a turn carries before your words, the hooks, exo's tool descriptions and the prompts
for exo's own model calls. Editable segments are boxes whose placeholder is the default, and an
empty box uses it. Choosing a project edits that project's overrides and renders the locked parts,
such as its check policy and README stack, as its agents get them; a project's own Settings page
has the same overrides. See [prompts and context](../internal/app/prompts.md).

**Claude Code crashes.** A failed agent process reports its exit status and the final 64 KiB of
stderr in the chat error, including any Bun crash banner, runtime version and stack trace it emits.
Earlier diagnostics are marked as omitted when the limit is exceeded. exo drains stderr before
reporting the failure; saved chat errors pass through the normal secret redaction.

**Effort.** The composer has a stepped reasoning-effort slider for every adapter,
before starting a chat and between turns. Its levels depend on the selected model: Claude Code's
documented effort levels, or the levels reported by pi and Codex. Unsupported
models show a disabled control. **Default** leaves the agent's settings (and any model variant pinned
in the roster) alone. Explicit choices are saved per chat, not to your account. Higher effort may take
longer and cost more; the same level isn't equivalent across models. Claude Code resumes the same
session in a new process when effort changes. pi applies explicit levels between turns and restarts
to restore the default when an override is cleared. Provider or organization limits can still cap the effective effort. Codex discovers models, efforts and the explicit Default effort through `model/list`; clearing an
override resets it before the next turn.

**Agents.** Each harness is an adapter in `agent/`, and the rest of exo reaches it only through the
`Runner` interface and its `Kind`: whether chats can be sandboxed, get a generated name, read
`AGENTS.md`, and how old chats were billed. Adapters call back through `Host` and get a narrow view of
the chat. So a new agent is one file and one `Kinds` entry; see `agent/README.md`.

**Settings forms.** Flat settings sections (Chats, Search, Limits, and each agent's own block) are
drawn from field descriptors the server sends: label, help, kind and bounds. Saving checks the values
against the same descriptors, so the page and the server can't disagree. See `fields/README.md`.

**Attention.** The home page is one queue across all projects: blocked agents, then failures, then
finished work you haven't seen. Press `1`–`9` to jump to a project page, `0` for the queue, `n` for the next chat that
needs you, and `⌥1`–`⌥9` to start a chat in that project.

**Languages.** Every language needs a formatter, a linter, a type checker and a test runner: the
checks. Fixes, autoformat and lint fix, are optional and run before the checks after every turn, so
the agent sees only what tooling couldn't settle. exo picks them:

| language | format | lint | types | tests | fixes |
|---|---|---|---|---|---|
| Go | gofmt | go vet | go build | go test with a coverage profile | gofmt -w |
| Python | ruff | ruff | pyright | pytest with pytest-cov, under uv | ruff format, ruff check --fix |
| TypeScript, JavaScript | Biome | Biome | tsc | node --test with coverage | biome format and lint --write |
| Rust | rustfmt | clippy | cargo check | cargo test | cargo fmt, clippy --fix |

A project declares the languages it uses in the `[tools]` table of its `mise.toml`, pinned to exact
versions; exo installs them through mise before the checks run, and the `tools` check reports what
is undeclared, unknown, loosely pinned or under a week old. See [project commands](commands.md).

By default they run after every agent turn, in a pre-commit hook and before every merge.
Tests run only in modules or packages that hold test files, under the same time limit as the other
steps (**Settings → Limits**). A `${coverage}` argument names a file the command writes coverage to,
as Go's profile in a Go module and lcov elsewhere; a passing run records it per file against the tree it
tested, for the History tab. Rust records none by default; set its tests command to
`cargo llvm-cov --lcov --output-path ${coverage}` to add it.
The **Checks & requirements** panel at the top of each project page toggles formatting, linting,
type checks, tests, supported-file enforcement, folder READMEs, README length, dependency age, commit size,
commit messages, commit author and secrets. Its **Commits** section sets message rules and who commits.
Changes save in exo's project settings and apply to existing chats too. Disabled checks appear as
skipped. The commit identity is written into each chat worktree's own git config, so every git
command there, including rebases, amends and hooks, commits as the project; saving a new identity
rewrites every open chat's worktree at once, and the main checkout keeps its own. The commit hook
that adds the chat reference also refuses a commit by anyone else before it exists, naming the fix,
so the commit author check mostly catches commits made outside exo. See [project check controls](../web/src/projects/checks.md) for policy and limit behavior.

A file in any other language fails the check unless it matches the exempt list, which covers docs, config, shell, SQL,
HTML and CSS by default. Repos extend it in `exo.json`:

```json
{
  "exempt": ["*.zig", "experiments/"],
  "allow_deps": [{ "name": "left-pad", "version": "9.9.9", "reason": "CVE fix, can't wait" }],
  "allow": ["solidcraft-cli", "pnpm test"],
  "container": "sandbox/Containerfile",
  "ports": ["GRPC_PORT"],
  "site": "site"
}
```

`allow` adds shell command prefixes agents run without asking, on top of exo's own. exo reads it from
the project's main checkout, so a prefix takes effect once the change lands, not when an agent edits
the file in its worktree. `container` names the project's own image recipe for container chats; see
the Sandboxes section. `ports` names extra port variables the preview task needs beside `PORT`; see
[preview servers](preview.md).

Check commands do not create the managed Chats workspace or install Git hooks. The workspace is
provisioned when the server starts; its initial commit skips hooks. Pre-commit checks use the caller's
index explicitly, including the temporary index Git uses for a commit of named paths.
Checks and merges retry a failed dependency setup once, then report the current failure including
the setup process's stderr. Successful setup is reused without reinstalling dependencies.

**READMEs.** Every folder that directly holds files needs a `README.md` of at most 60 lines. Folders
that only hold subfolders, dot-folders, `testdata`, `fixtures` and vendored or generated code are
skipped. Add `"folder/"` to `exempt` to skip others, or set `readme_max_lines` in `exo.json` for a repo
with a long public README. The project panel can override that limit; leaving its line-limit field
blank inherits `exo.json`. README presence and length can be disabled independently.

The initial briefing includes the READMEs from the repository root down to the project's starting
directory in the chat worktree. It asks each agent to consult the applicable folder guidance as it
works elsewhere. Keep READMEs short and describe the folder's purpose and rules. Link to separate topic documents for feature behavior and read only the relevant topics.
Links are relative to their README and are not expanded into context automatically. Update a README
only when its purpose, boundaries or rules change; code volume does not imply stale guidance.
Use the generated file map for inventories. Group source, tests and documentation by responsibility;
extract a folder or package when it has a clear boundary and dependency direction.

- Claude Code gets the stack in its system prompt, and a per-chat hook adds deeper READMEs the first
  time it touches a folder with a file tool. Shell commands don't trigger the hook.
- pi and Codex read `AGENTS.md`, so their worktrees get links from `AGENTS.md` to each `README.md`.
  The links are ignored by git. A folder with its own `AGENTS.md` keeps it.

**Context tray.** Above each composer, chips show what goes to the agent with the message and roughly
how many tokens each costs. A new chat starts with the README stack, which can't be removed, and the
file map: each code file's line count and top-level symbols with line numbers, so the agent can open
the right lines instead of whole files. Add a file with "+ File", or drag one in from a diff header or
a Read or Edit row. Replies start with an empty tray. Attachments are put in front of the message they
go with, and the message shows what was attached.

Context only ever gets added, never edited in place, so the prompt cache keeps working. The system
prompt is fixed when a Claude chat first starts and reused on resume, so a README edited later
reaches the agent through the hook rather than by changing the prompt.

Claude Code chats leave out the claude.ai connectors and synced skills from your account, which add
about 6k tokens to every chat. A repo's own `.mcp.json` still loads, and a repo with `.claude/skills`
or `.claude/commands` keeps all skills. When a large chat has been idle over an hour, its prompt cache
has expired, so the chat warns that a reply will pay to write the whole history again.

**Dependencies.** Every locked version, including transitive ones, must be at least 7 days old. exo
reads `package-lock.json`, `go.mod`, `uv.lock` and `Cargo.lock` and asks each registry for the
publish date. `allow_deps` is the only exception, and it needs a reason. Install scripts stay off.

**LOC.** Counted with [scc](https://github.com/boyter/scc) per project, over the base branch's
first-parent history, sampled to at most about 400 commits. The first count installs a pinned scc
with `go install` into `~/.exo/tools/scc/`, once that version is at least a week old. Only files exo
treats as code you wrote count, so tests, vendored and generated code, prose, config and binaries
don't, and scc leaves out comments and blank lines. Counts are cached by tree, so a commit that didn't
touch a project costs nothing. The project page backfills history in the background and says how many
commits are still being counted.

**Coverage.** Each passing tests check keeps the coverage its run wrote, by file, against the tree it
tested, in `~/.exo/cache/coverage.json` and a file per tree beside it. Only the code exo counts as yours is
kept, so test files and vendored code don't dilute it. Nothing is computed for old commits: coverage
starts with the first run after this check exists. The code map colours files and folders from red to
green by their covered share and names the commit when the base tree itself hasn't been measured;
the Lines of code chart draws coverage as a dashed line through the commits whose tests ran.

**Usage.** Each turn records its tokens and cost by model in private SQLite history. Dollars are kept
in two separate columns, because they mean different things. **Billed** is what API logins actually
cost. **API equivalent** is subscription use priced at known API rates, for comparison only. exo tells
them apart from what Claude Code reports about its login; pi uses its provider's OAuth or API-key login type. Codex reports its account type; unknown model prices are labelled unknown, never free.
Claude Code and pi report dollars themselves. Codex reports only tokens, so exo prices them at public
standard-tier rates from [models.dev](https://models.dev): a snapshot ships with exo and a copy in
`~/.exo/codex/prices.json` is refreshed about weekly in the background. Fast-tier and negotiated
rates aren't known, so those turns are priced as standard.
Cache reads are shown apart from tokens, since they can outnumber everything else.

The usage meter keeps Claude and Codex limits independent, with one labelled gauge per reported
window. Below them, an API gauge shows billed dollars over a rolling hour, day, week or
month against a limit you set on the **Usage** page, or as `budget` in `config.json`. That one covers
pi and any Claude Code or Codex API login. It's a gauge and doesn't stop anything. Hovering the meter shows token totals. A chat that stops on a limit shows
as **Out of quota** in the attention queue.

**Continuing on another agent.** With **Continue on another agent when out of quota** on in the Chats
settings (`continue_on_quota`, off by default), a chat that stops on a limit moves to the roster agent
with the most short-term quota left, keeping its worktree and branch, and carries on. It costs more
than a resume: the new agent starts a fresh session with the conversation pasted in, so it writes a new
prompt cache and uses much more context. It doesn't get the old session's tool output and may re-read
files. The chat notice names both models. A chat moves once per message you send, and stays **Out of
quota** when no other agent has quota. pi reports no quota, so a chat on pi never moves away from it.
Each assistant message and usage row keeps the model that produced it.

**Failed checks.** When checks fail after a turn, exo sends the failures back to the agent, up to
`auto_fix_rounds` times (2 by default; 0 turns it off). A message from you resets the count. If it
still fails, it goes to the attention queue. Chat worktrees install dependencies first, and a failed
install shows as a check.

**Restart.** On exo's own repo the project page has Restart frontend and Restart backend, both built
from the main checkout as it stands. Restart frontend rebuilds the UI and serves it from `~/.exo/ui`
without stopping exo, so running chats carry on and open pages reload. Restart backend, offered when
exo runs as a login service under launchd or systemd, runs `setup-service.sh`. It stops every running agent, and they pick up
again on your next message. If the build fails, exo keeps running. If the new build won't start, the
script restores the previous one. Output goes to `~/.exo/restart.log`. `exo restart [backend|frontend]`
presses the same buttons from a terminal and waits to report whether a backend restart worked.

The "Restart on merge" switch restarts whatever each merge changed, as long as the main checkout is
on the base branch. A merge that only touches `web/` restarts the frontend. Anything else restarts
the backend, once no chat is working or waiting on you, so merges meanwhile share one restart. Docs
and `loc.svg` need neither.

**LOC plot.** Add `![Lines of code](loc.svg)` to a project's README and exo keeps that chart current.
It goes inside the commit it describes, on the base branch only: the pre-commit hook adds it to direct
commits, and a merge amends it into the commit being landed. Both draw what's counted so far plus the
new commit, so committing stays quick while history backfills. `exo plot` counts everything and draws
it right away. In a monorepo each project counts only commits that touched its folder. The file adapts
to light and dark mode and is marked `linguist-generated`, so GitHub collapses it in diffs. Besides the
total it and the project page draw a line per language that ever reaches 2% of the total, with the rest
as Other.

**History.** Chats live in `$EXO_HOME/history/history.sqlite` (normally `~/.exo/history/`),
outside source repositories. Images and raw resume artifacts live in private adjacent storage.
`exo backup <dir>` writes everything exo holds, repos included, into a folder you choose, and `exo restore`
brings it back after a loss. For a planned transfer to a linked device, use **Make Home** in
Machines. See [storage and recovery](../internal/app/history.md) and [moving Home](machines.md#moving-home).

New chat commits carry a random `Exo-Chat` trailer. Project history links it to the local conversation;
it reveals no conversation contents, but commits sharing a reference can be grouped. Chat actions
export Markdown or JSONL text without tool payloads, attachments, context or raw sessions.

**Search.** **Search** in the sidebar (or **/**) ranks private conversations by keyword using SQLite
full-text search. Filter by project, status, agent, model and updated dates; filters work without
keywords. By default only merged, closed and previously imported chats appear. The last word matches
as a prefix while typing. Results open the matching message. Agents use the same search through `search`
and read ordered pages through `read_chat`, accepting a chat ID, opaque reference or commit hash.
Tool output is readable but excluded from keyword indexing. **Settings → Rules → Search** controls
agent result counts (5 by default) and the maximum per search (30).

**Limits.** **Settings → Rules → Limits** sets how long exo's own work may take and how much it keeps:
a check step, a GitHub clone, how long unclaimed proposals and held calls
are kept, and how many chats the Usage page lists. The default and largest GPU disks and the boot deadline sit with SkyPilot's other limits. A limit left at 0 in `config.json` uses the
default.

**Tool permissions.** Review cards offer **Allow once** and **Deny**, and a shell command's card
also **Allow `<prefix>` for this chat**: the command's program, with its subcommand for tools like
`git` or `npm`, is allowed for the rest of the chat without another review. A line that chains
commands or uses substitution has no prefix to allow.
Native permission grants show their duration. exo keeps a redacted log of observed calls and decisions in SQLite.
Claude Code and pi use exo's built-in shell prefixes plus the project's own from `allow` in
`exo.json`. A container chat also gets prefixes that are only routine where scratch files and
installs can't touch your machine: `cd`, `mkdir`, `touch`, `python`, `uv init`, `uv add`,
`uv sync`, `uv pip`, `uvx` and `pip install`. Codex uses its native sandbox, which can run commands without sending a request to exo. On a managed MCP server, the tools you listed as
running without review are called freely; its other tools, browser code execution among them, and
unrecognized MCP tools follow their approval path.

**Request review.** Every request that would reach you goes through exo's review stages first:
shell commands, file edits, web and MCP tools, permission grants, and gateway calls such as
`host_run`. The decision model sees the request, the agent's reason, the folder and whether it
runs here or in a container. The rubric follows that boundary: in a container, writing anywhere,
scratch projects, package installs and deleting the agent's own scratch folders are routine, and
only publishing, pushing, sending, spending, credential changes or destroying committed work are
not; on your machine, safe means reading, building, testing or changing files in the working
directory. When its probability that the request is routine and safe reaches
the threshold under **Settings → Decisions** (0.95 by default), exo approves it and logs the model
as the decider. Otherwise, or if the model call fails, the card appears with each stage's
assessment. Stages never deny, and a threshold of 0 turns the stage off. Requests a harness allows
under its own rules never reach exo, and Codex requests it can only decline skip review.

**Ideating and implementing.** Every chat starts out ideating: agents read and discuss before edits.
Think and Build are workflow guidance; both use the same permissions, sandbox and approval policy. Approving a proposed plan enters Build; the chat stays there after the task lands until you ask for plans again.
**Propose plans** asks for 1–3 approaches, from a focused fix to a structural improvement.
Choose a concrete plan and approve its abstract with Do now or Save for later. The exact scope
is retained on the work item and passed to its execution chat.

New chats default to **Auto**, choosing the roster agent with the most reported short-term quota remaining. Exhausted limits exclude an agent; unknown or expired readings fall back to roster order. The chat notice explains the selection, which stays fixed for that chat.

All agents offer choices through exo's own MCP tools, served at `/mcp`: `propose` for plans and `ask`
for clarifying questions, with 1–5 options each. Their own question and plan-approval tools are turned
off. The options show above the reply box. Pick one or more, add a note if you like, and send from the
box as usual, with images and tray items too. Picking a plan switches to implement without asking for
plans again. The task ends with the turn that commits it, but the chat stays implementing, since a
merge keeps it open and follow-ups should land the same way; Propose plans takes it back to ideating.
While implementing, a turn can't end with uncommitted work.
A Claude Code `Stop` hook sends the agent back to commit once, and after that exo sends a follow-up
message, sharing the auto-fix limit. If an ideating turn commits anyway, through a shell command, the
commits get the same checks and auto-merge as an implementing turn's. If it leaves changes uncommitted,
the chat says so and leaves the decision to you. Merge doesn't depend on the mode, and keeps the chat open.

**MCP servers.** Besides its own, exo gives chats the servers under **Settings → Services → MCP
servers**: each has a name, a stdio command or a URL, the projects it applies to, and the tools that
run without review. New chats start them beside the agent, in Claude Code, Codex and pi alike. The
managed Playwright browser is the built-in entry. To let agents drive another program, such as a CAD
app with an MCP server, add its command here, for example `["solidcraft-cli", "mcp"]`, and list its
read-only tools as running without review; every other call shows up for review. exo checks a
server before saving it, lists its tools and ticks the ones it marks read-only. **Import from other
apps** offers servers Claude Code, Claude Desktop, Cursor or Codex already have, without their env. A command may use
`${dir}` for the project folder and `${chat}` for the chat ID. A command starts where the chat runs,
so a container chat only runs what its image holds; for a program on this machine, such as a desktop
app you want to watch the agent drive, set **Runs** to Home: exo starts one instance here and
relays it to every chat through its own `/mcp`, so container chats reach it too. For an app on another
of your machines with exo installed, such as a Mac while Home is a Linux box, set up the server in that
machine's Claude Code, Claude Desktop, Cursor or Codex, then import it here or pick the machine under
**Runs**: it runs there and is relayed the same way. Details in
[MCP servers](../internal/app/mcp_servers.md).

**Gateway.** exo's `/mcp` server also fronts outside services. exo keeps their keys in
`~/.exo/secrets.json`, makes the calls itself, and redacts the keys from logs, so agents never see
them. Each tool has a policy, changed under **Settings → SkyPilot**: it runs without asking, the
agent's harness asks, it is approved in exo, or it is hidden. A tool approved in exo doesn't run when
called. exo holds the call, the agent ends its turn, and a card in the chat and the queue shows what it
would do. The gateway waits for that per-call decision. Once you've approved or declined
every call the turn held, the approved ones run and the agent hears how each went. Replying without
deciding expires the waiting requests. Browsers always send an Origin, so `/mcp` refuses any request that has one,
and no web page can call it. Each agent's MCP config carries a token for its chat, derived from exo's
API token, so `/mcp` refuses other programs too, and a gateway call knows which chat made it.

**SkyPilot.** Agents can look up catalog prices with `sky_gpus` before you add a key. Save a
RunPod API key under **Settings → SkyPilot** to enable `sky_launch`, `sky_status` and `sky_down`.
Running rentals are listed under **Settings → Machines**.
Each launch requires approval in exo. The card shows the GPU, hourly estimate, rental deadline,
and estimated total. SkyPilot installs on first use under `~/.exo/tools/skypilot` with a pinned
version and a fixed dependency publication cutoff. exo installs its pinned uv through mise if needed.
The host needs OpenSSH and rsync.

The RunPod key and SkyPilot state live on this machine under exo's private home. exo gives
SkyPilot an authenticated local API and excludes the RunPod credential from cluster mounts.
When provisioning finishes, SkyPilot writes an SSH entry and exo includes its generated hosts
from `~/.ssh/config`. Use `ssh <cluster>`, `scp` or `rsync` from this machine. Container chats
can manage rentals through exo's tools and need approved `host_run` commands to use host SSH.

The SkyPilot gauge shows estimated usage over the past 24 hours and the hourly rate of running
rentals. exo refreshes the estimate before holding a request and again on approval. Reaching the
cap blocks new launches. Existing rentals keep running until their deadline or earlier termination.
exo checks deadlines once a minute and catches up after a restart. Termination deletes the
cluster's disk. A chat with a rental stays open past its normal expiry. Closing it offers to
terminate the rental. Rentals from ended chats appear in Settings and in the gauge's count. The RunPod console shows actual charges.

**Hosted pages.** A project's `site/` folder is served at `http://<project>.localhost:<port>/`. That's
a separate origin from the app on purpose: pages an agent wrote must not be able to reach the API
that approves its actions. The API refuses other origins and hostnames. The site folder must be inside
the project, and links out of it are refused, so `exo.json` can't publish your home folder.

**Signing in.** The API needs the token in `~/.exo/token`, made on first start. `exo open` opens a link
that sets it as a cookie in your browser, once per browser, or you can paste it on the sign-in page.
Programs and agents on the same machine are on loopback too, so this, not the address, is what keeps
them from approving their own calls. No other page may frame the app (`frame-ancestors 'none'`), and
`~/.exo` is readable only by your account.

**From your devices.** Home is meant to run on a server box while you work from a laptop or phone.
exo keeps listening on loopback; to reach it from your devices, a proxy on Home's machine
serves it over HTTPS on your private network, and exo accepts that one extra hostname. With
[Tailscale](https://tailscale.com) on Home and your devices, exo does this itself at start: it takes
the machine's tailnet name as `public_host` when none is set and runs `tailscale serve --bg 7777` when
nothing is served yet. Each chat's [preview server](preview.md) is published the same way on its own port. If that fails, Machines says why, and so does `setup-service.sh` after it starts
exo. On Linux, tailscaled only lets root or its operator change Serve, so the script runs
`sudo tailscale set --operator=$USER` once and restarts exo. By hand it is:

```bash
tailscale serve --bg 7777        # prints https://<machine>.<tailnet>.ts.net
```

The hostname sits under **Settings → Rules → Remote access**, or as `public_host` in `config.json`,
and a QR code of the phone's sign-in link appears there; `exo open --remote` prints the same code in a
terminal. Scan it with the phone on the tailnet, and the link sets the cookie once, like `exo open`
does here. Then add the page to the home screen. Requests for the public host pass the host check
that refuses every other name; the token, the sign-in and the API are otherwise unchanged, and the
cookie is marked Secure when it is set over HTTPS. HTTPS is what makes the microphone and dictation
work on the phone: browsers only allow them on a secure page, and Tailscale Serve provides the
certificate. Hosted project pages at `<project>.localhost` stay on this machine. Leave the host blank
to turn remote access off. Other proxies work the same way as long as they forward the hostname
and set `X-Forwarded-Proto: https`; a public tunnel would expose a page that approves shell commands,
so keep to a private network.

**By voice, with no screen.** With the phone reachable, a Siri Shortcut runs exo from earbuds with the
phone locked: Siri listens, exo acts, Siri speaks the answer. exo has no speech code; the shortcut's
Ask for Input and Speak Text actions do the listening and talking on the phone. Under **Settings →
Rules → Remote access** a *voice token* appears as text and QR. It opens only the three voice routes,
so the shortcut never holds the sign-in token, and *Reset token* invalidates every copy. Build two
shortcuts:

- **exo**: *Ask for Input* (Text, "What should exo do?") → *Get Contents of URL*, `POST`
  `https://<host>/api/voice/say`, header `Authorization: Bearer <voice token>`, request body JSON with
  `text` = Provided Input → *Get Dictionary Value* `text` → *Speak Text*.
- **exo next**: *Get Contents of URL*, `GET` `https://<host>/api/voice/next?wait=25`, same header →
  *Get Dictionary Value* `text` → *Speak Text*. Put it in a *Repeat 4* for a longer wait, or follow it
  with the first shortcut's steps to answer in one go.

Say "Hey Siri, exo" and then: **stop** or **interrupt** to stop the current chat and nothing else;
**allow**, **yes**, **deny** or **no** for the approval it is waiting on; **two** or **pick one and
three** for a proposal's numbered options; **new chat on exocortex, fix the sidebar** to start a chat,
or **new chat on exocortex** alone and give the first message next; **switch to sidebar icons** or
**switch to exocortex two** (project and seat) to change chats; **what's up** for a brief of what
needs you and what is running; **where am I** for the current chat; **next** for what a second
shortcut would read. Words that match none of these, or name a chat or project exo can't find, go to
the **Voice navigation** flow under **Settings → Models**: a cheap roster model sees the open chats and
reads the intent, so "tell the quota chat to also update the docs", "jump to the icons one" or "which
chats are open" work, and dictation's mangling of names is forgiven. Exact commands never reach it, and
without a model or when it fails the words are a plain reply. Anything else is a reply to the current chat, which is the chat you last spoke
to or heard from. A reply to a chat that is still working is refused with that advice, never queued:
say stop first if you want it now. Messages sent this way carry a note that the reply will be read
aloud, so the agent leads with plain sentences, and they are labelled "by voice". Replies are read
with code and links removed and cut at a sentence end once they run long; the rest is on screen.
Every answer carries a `kind` (sent, stopped, answered, picked, started, switched, brief, prompt,
reply, ask, pick, failed, checks, working, quiet, error) so a shortcut can play a sound for some and
speak others. macOS Shortcuts has the same actions, and `say` speaks from a terminal.

**Sandboxes.** Under **Settings → Rules → Machines** you choose the runner new Claude Code, Codex and
pi chats get; a project's **Run new chats** setting and the new-chat composer can override it, and each
chat shows its runner beside its model. See [what runs where](machines.md) for the model. On
this machine, as before, an agent can read anything your account can. In a Podman container, each
chat gets `exo-<chat id>`, which sees its worktree, the repo's git folder, the project's main
checkout read-only at its own path, and, read-only too, the folders you list under the project's
**Container chats** setting; nothing else. Nothing under `~/.exo` can be listed.
The git folder is writable, so agents can delete refs and finish rebases, but its config, hooks,
`info`, submodule folders, other chats' git folders and the files that point git elsewhere are
mounted read-only, so an agent can't plant something that runs when exo runs git out here, and exo's
own git names each chat's git folder outright. A container keeps the git config it started with, and
one created before this layout keeps the old read-only folder until its chat closes. Commits made inside are by the repo's `user.name` and `user.email` on this
machine, or `exo <exo@localhost>` without them. Claude Code, the pre-commit hook, exo's checks, and worktree setup
all run inside, through a Linux build of exo that `make` puts beside `exo`. From inside, exo is only
reachable at `host.containers.internal`, for `/mcp`. The image comes from `sandbox/Containerfile`
and is renamed when the file changes. A project with heavier needs, like CUDA or a simulator, names
its own Containerfile under `container` in `exo.json`; it starts with `ARG EXO_BASE` and
`FROM ${EXO_BASE}`, which exo fills with its image, and `COPY` paths are relative to the file's
folder. exo reads it from the main checkout, so a change applies to new chats once it lands, and
tags the image by both files' content. Images build in the background when exo starts, a merge
lands or the container runner is chosen, so a chat waits only for a build still under way; the log
is `build.log` or `build-<project>.log` under `~/.exo/sandbox`. A finished build removes the images
it replaces, except those a running chat still uses. Containers can't use your
Claude sign-in, so save a token from `claude setup-token` on that page. A chat keeps its sandbox, and
its container goes when the chat merges or closes. `idle_minutes` (15 by default) also stops idle
containers, using the same timeout as agent processes. Setup, checks and live agent
approvals keep the container awake; the idle interval starts again when work finishes. exo checks
once a minute. The chat stays open, and the next message or check starts the same container
and resumes saved agent sessions when needed, without rebuilding the image or reinstalling dependencies.
Worktree files, the container's writable layer and saved sessions stay; background servers,
in-memory state and `/tmp` do not. On macOS, the shared Podman VM stays running.

On Linux, exo runs containers with rootless Podman and asks it how they get their network. Both
backends give `host.containers.internal` an address that reaches this machine's LAN address, which
exo's loopback listener doesn't answer on, so exo maps the name to the loopback itself: through
pasta's `--map-host-loopback` at 169.254.1.3, or slirp4netns's `allow_host_loopback` at its
gateway. A Podman 4 that can't say which it uses is taken to be slirp4netns. An NVIDIA GPU reaches
every container once a Container Device Interface spec for it exists: install the NVIDIA Container
Toolkit and run `sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml` once, which the Machines
page asks for while a driver is loaded without a spec. The toolkit's service regenerates the spec
when the driver changes; the image has the GL and EGL loaders, so headless rendering with
`MUJOCO_GL=egl` and the like works. No `podman machine` is needed on Linux; the Machines
page says so when Podman is missing or not answering, with the rootless prerequisites. Chat setup
probes exo's MCP URL from inside the new container and fails with that URL when it can't be reached.
This is separate from `chat_lifetime_minutes`, which closes read, unanswered chats.

Codex in a container uses the image's pinned Codex and a Codex home of its own,
`~/.exo/sandbox/<chat>/codex`, which keeps its threads for a reopened chat. It never sees your
`~/.codex`: exo refreshes your own ChatGPT login here and hands the container only short-lived access
tokens, through the app-server's `chatgptAuthTokens` login, which CLI 0.167 marks unstable and for
OpenAI's internal use, so a later CLI may break it. An API key or keyring login can't be passed in.
Codex's own sandbox can't run inside the container (bubblewrap can't mount there), so every turn,
ideating or not, runs with the container as its only boundary: commands reach the network, can write
the repo's shared git objects and refs, and run without a card unless Codex asks to go further.
`/tmp` is private to each container.

**Looking at pages.** A project's web interface is its preview server, the `preview` task in its
`mise.toml` (see [project commands](commands.md)) serving on `$HOST:$PORT`. exo runs it per chat, on the chat's port, from **Start preview**
in the chat header or the agent's `preview` tool, and publishes it on your tailnet, with a fixed
per-project address that follows the preview you last opened, so the link in the
header opens from any device; a browser setting under **Settings → Rules → Chats** opens a tab when
one comes up. The agent inspects the same server with Playwright MCP. See
[preview servers and chat images](preview.md) for ports, lifecycle, screenshots and related commands.

Chat naming uses the roster entry selected under **Settings → Models → Small tasks**, regardless
of which agent runs the chat. Select your Luna roster entry there to name chats through Codex.
The first message remains the title until naming succeeds; naming tries at most twice.
Existing names stay intact.

**Model flows.** Small tasks, voice navigation and model-based decisions select entries from the same
roster used for chats, under **Settings → Models**. Without an explicit selection they follow the first roster
entry. Editing that entry changes future flow calls too; reassign a flow before removing or renaming
its selected entry. Models, including local models, are configured once in the roster and use their
agent's existing sign-in. Short text calls run on this machine outside repositories, without creating
an exo chat or worktree. Existing explicit Claude choices map to a matching roster entry; unmatched
old choices show a configuration error until reassigned. Local text servers now belong in pi's model
configuration and the roster, rather than a separate flow URL.

Decisions also offer **Local** and **Hosted** profiles for System One servers. Each can use a
custom base URL, model ID and API key. The default Hosted endpoint is TypeSafe Jev, which requires
its key. Existing Jev and Kev selection, URLs and model overrides carry over. **Try it** compares
two providers and shows the model reported by each server, its decision and any reason for
deferring. Calls and their reported usage appear on Usage.

On Apple Silicon with macOS 14 or newer, **Install** under the Local profile can provision either
Decider Flash 4B in 4-bit MLX or Kev 4B in BF16. Exo installs its own Python runtime,
dependencies and weights under `$EXO_HOME/tools/decisions`. Flash downloads the original checkpoint
and converts it locally, so setup temporarily needs space for both copies. Exo verifies a decision
before updating the Local endpoint. Select **Local** to use it for approvals. Exo starts the server
on loopback again on the first decision after a restart. Enter a URL and model ID to use a custom
System One server on any platform. An abstention, truncated input or failed decision goes to human
review.

## Codex lifecycle and recovery

Codex uses bidirectional app-server JSONL over stdio, with one process per active chat, idle shutdown,
interrupt, native thread resume and explicit forks. Close/reopen retains the thread ID. Personal
Codex configuration is unchanged; MCP authentication uses child environment variables.
On this machine, every workflow mode uses workspace-write. In a container, both use the container as the boundary (see Sandboxes). exo retains its checked commits, bounded nudges, auto-fixes and checked merge flow.

Codex currently uses native sandbox approvals, not exo's command-prefix allowlist. In-sandbox
commands can run without a card, and this limitation is shown on every Codex chat. Native command,
file and network requests use the attention queue. Native permission profiles can be granted for
a single turn. Think and Build use the same approval behavior. The core still enforces bounded commit
nudges, checks and checked merges. The initial briefing includes folder guidance for the starting directory.

Raw thread exports pass through the existing redactor, with inline images stored separately. If native
history disappears, exo starts a new thread from saved conversation text and displays a recovery
notice: tool state, reasoning and image fidelity can be lost. Usage saves cumulative baselines and
subtracts turn deltas, excluding cached input and reasoning subsets from double counting. Prices come
from the models.dev catalog for exact model IDs only; other costs remain explicitly unknown.

Verification on 2026-11-07 used Codex CLI 0.167.0 and a disposable repository: ideation → exo proposal
→ selected implementation → approval denial/allow → commit and checks → checked merge. The same
native thread survived an exo restart and close/reopen; an attached red image was identified correctly.
The Usage UI was inspected in a headless browser with separate agent quota fixtures. Automated tests use
fake processes only and cover ordering, effort reset, forks, missing threads, concurrent chats,
interruption, crashes, token baselines and redaction.

## pi lifecycle

See [the pi adapter](../agent/pi.md) for installation, approvals, session recovery and container credentials.

OpenCode is retired, and saved OpenCode chats and roster slots are no longer migrated.
