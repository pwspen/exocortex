# How exo works

## Task queue

Work enters the queue from a chat, not a form. Approving a plan with **Save for later** records the
approval on the chat without starting a turn, and adds an entry to `~/.exo/tasks.json`. **Do now**
approves the same way but starts at once, waiting if quota is exhausted. Sending a new message to a
chat with queued work replaces that entry. The Tasks page manages what's queued: move entries up/down
to set priority, or pause, resume and cancel them. Dependencies unblock only once their linked chats
have merged. Questions, approvals, failures and work awaiting review use the existing attention
queue. Stop a live chat before pausing or cancelling its task.

After a merge, exo looks through the conversation for up to three ideas that were discussed but not
implemented and lists them on the chat. **Explore** or **Plan this** opens one linked ideating chat
per idea. Suggestions never authorize anything: the new chat needs its own approval before it can run
or be queued.

The scheduler is Go code, with no LLM deciding what to do. It runs only approvals a person gave,
resuming the original chat so the approved scope and discussion stay with the work, and checks the
approval again before dispatch. At **Parallel agents = 1**, it finishes checks and an
authorized merge before starting the next task from the current base. A task without auto-merge
waits for your review while other independent work may proceed. Existing per-repo merge locks,
rebases and checks govern landing; failed merges retain the normal bounded repair path.

Settings → Rules → Task scheduler accepts a decimal target, default **1.0**. At **1.5**, one worker
runs continuously and a second runs roughly half the eligible time. Workers start and retire at
task boundaries; a long task can temporarily overshoot. Human-started chats count toward this
global target. Independent repos are preferred for additional workers. Achieved concurrency is
measured since server start, excluding periods without enough Ready work or available quota.
Idle time earns no credit, positive credit is capped, and overshoot is repaid before another extra
worker starts. This targets active agent time, rather than a particular dollar spend.

Pausing the scheduler prevents new dispatches, quota resumes and automatic merges; live turns and
already-started operations finish. Subscription cutoffs wait for the reported reset (at least a
minute) and retry the same chat at most three times. A server restart reconciles merged tasks and
leaves interrupted or uncertain claims in Needs you with their existing chat identity, so work is
never silently dispatched twice. Resume those chats explicitly. Native permissions still apply.

## Using exo

**As an app.** To keep exo out of your browser tabs, install it: Chrome's Install app button in the
address bar, or Safari's File → Add to Dock. It gets its own window and Cmd-Tab entry, and its Dock
icon counts the chats that need you. Firefox can't install sites on macOS without the PWAsForFirefox
extension, and has no Dock badge. In Chrome, the chevron in the app's title bar hides it, letting
exo use the full window height, with the window controls drawn over the page.

**Importing.** Add project accepts a local path, a folder inside a repo, or a GitHub repo, which `gh`
clones into your first `scan_dirs` folder. Before anything is set up, a report shows languages,
missing tools, an existing pre-commit hook and what fails today. Inspecting runs the checks without
formatting, so tracked files stay as they are, though tools may leave ignored caches like
`.ruff_cache`. The base defaults to the repo's default branch, not whatever is checked out.

**New projects.** The same page (or `exo new <name>`) starts an empty repo in your first `scan_dirs`
folder, with a README on `main` as its first commit, and adds it.

Existing and new projects use the same check policy. Enabled checks block commits and merges on
failure. Turn individual checks off under **Checks & requirements** on the project page to relax
requirements for an existing repo. **Fix these** starts a chat with the current failures as its prompt.

**Past Claude Code chats.** The project page can import sessions that ran in that repo. A preview shows
each session with its redaction count, and you pick which to keep. They become private read-only history: normalized messages only, with images left out. **Continue** makes one live, in a worktree
from its original branch if that still exists. It forks the session, so the original is untouched, but
files it left uncommitted back then aren't included. Subagent transcripts aren't imported.

**Projects.** A project is a repo plus a path, so one repo per project and a monorepo work the same
way. Add a whole repo, a folder inside one, or use `--monorepo` to add each top-level folder.
Chats only start inside a project.

**Chats.** Keep chats short, one per commit or small change. Each turn re-sends the whole history,
and once the prompt cache expires a reply pays to write all of it again. Unrelated context also makes
the agent worse. That's why starting, closing, reopening and auto-closing are all one step. The **+**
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
rebased result once. Checks run outside the repository lock against a pinned base commit. If another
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
failures, like local changes in the main checkout, are left for you. **Close** removes the worktree and keeps the branch,
committing any uncommitted work to it first. It only asks to confirm when the chat changed something.
Completion is published before background cleanup stops the agent, preview and sandbox and removes
the worktree. **Reopen** waits for that cleanup, puts the worktree back on its branch and resumes
the same session.
A chat whose last reply you read but didn't answer closes on its own after `chat_lifetime_minutes`
(60 by default, 0 for never), set under Settings, Chats.

**Tool waterfall.** When the window is wide enough, the gutter left of a chat shows each tool call as
a bar on its message's time axis, like a browser's network tab, with its duration. Gaps are the model
thinking. Tool times are when exo saw the call and its result.
The rail on the right is pinned: it lists the chat's commits with lines added and removed, newest at
the bottom, and stays put while the messages scroll under it. Commits stay on the chat after it
merges.

**Roster.** 2 to 5 slots, edited under **Settings → Models → Agents** and applied as soon as you save. Each slot
names an agent and a model, the first slot is the default, and open chats keep the model they started
with. The agent decides the login:

| agent | login |
|---|---|
| `claude` | Your Claude Code sign-in (subscription or API key). exo runs the unmodified binary and never touches credentials. |
| `codex` | Your existing `codex login`, subscription or API. Requires CLI 0.167+; one app-server per active chat, here or in its container. |
| `pi` | Your pi login or API key; custom providers in models.json. Requires pi 1.4+. |

Local models go through pi: register a provider in pi's models.json and add a provider/model roster slot.
Check `pi --list-models` to confirm the identifier. Under the roster, each agent has a block of its own
settings: Claude Code's sets one subagent model for all its chats, passed per process so your global
Claude settings stay untouched. They're kept under `agents` in `config.json`.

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

**Languages.** Every language needs a formatter, a linter and a type checker. exo picks them:

| language | format | lint | types |
|---|---|---|---|
| Go | gofmt | go vet | go build |
| Python | ruff | ruff | pyright |
| TypeScript, JavaScript | Biome | Biome | tsc |
| Rust | rustfmt | clippy | cargo check |

By default they run after every agent turn, in a pre-commit hook and before every merge.
The **Checks & requirements** panel at the top of each project page toggles formatting, linting,
type checks, supported-file enforcement, folder READMEs, README length and dependency age.
Changes save in exo's project settings and apply to existing chats too. Disabled checks appear as
skipped. See [project check controls](../web/src/projects/checks.md) for policy and limit behavior.

A file in any other language fails the check unless it matches the exempt list, which covers docs, config, shell, SQL,
HTML and CSS by default. Repos extend it in `exo.json`:

```json
{
  "exempt": ["*.zig", "experiments/"],
  "allow_deps": [{ "name": "left-pad", "version": "9.9.9", "reason": "CVE fix, can't wait" }],
  "site": "site"
}
```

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

They double as agent context. An agent gets the README of every folder from the repo root down to
where it's working, general to specific, read from its own worktree. Keep them short: what the folder
is and the rules that apply there. Link to separate topic documents for feature behavior and read only the relevant topics.
Links are relative to their README and are not expanded into context automatically. Update a README
only when its purpose, boundaries or rules change; code volume does not imply stale guidance.
Use the generated file map for inventories. Group source, tests and documentation by responsibility;
extract a folder or package when it has a clear boundary and dependency direction.

- Claude Code gets the stack in its system prompt, and a per-chat hook adds deeper READMEs the first
  time it touches a folder with a file tool. Shell commands don't trigger the hook.
- Codex receives a stable briefing, native README links, and current folder guidance before every turn.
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

**LOC.** Counted per commit from git, per project. Tests, blank lines, vendored and generated code
don't count, and neither do prose or config. To mark something else, use `linguist-vendored` or
`linguist-generated` in `.gitattributes`. Results are cached by blob, so history backfills on its
own when you add a repo.

**Usage.** Each turn records its tokens and cost by model in private SQLite history. Dollars are kept
in two separate columns, because they mean different things. **Billed** is what API logins actually
cost. **API equivalent** is subscription use priced at known API rates, for comparison only. exo tells
them apart from what Claude Code reports about its login; pi uses its provider's OAuth or API-key login type. Codex reports its account type; unknown model prices are labelled unknown, never free.
Cache reads are shown apart from tokens, since they can outnumber everything else.

The usage meter keeps Claude and Codex limits independent, with one labelled gauge per reported
window. Existing Claude readings migrate automatically. Below them, an API gauge shows billed dollars over a rolling hour, day, week or
month against a limit you set on the **Usage** page, or as `budget` in `config.json`. That one covers
pi and any Claude Code or Codex API login. It's a gauge and doesn't stop anything. Hovering the meter shows token totals. A chat that stops on a limit shows
as **Out of quota** in the attention queue.

**Failed checks.** When checks fail after a turn, exo sends the failures back to the agent, up to
`auto_fix_rounds` times (2 by default; 0 turns it off). A message from you resets the count. If it
still fails, it goes to the attention queue. Chat worktrees install dependencies first, and a failed
install shows as a check.

**Restart.** On exo's own repo the project page has Restart frontend and Restart backend, both built
from the main checkout as it stands. Restart frontend rebuilds the UI and serves it from `~/.exo/ui`
without stopping exo, so running chats carry on and open pages reload. Restart backend, offered when
exo runs as a login service, runs `setup-service.sh`. It stops every running agent, and they pick up
again on your next message. If the build fails, exo keeps running. If the new build won't start, the
script restores the previous one. Output goes to `~/.exo/restart.log`.

The "Restart on merge" switch restarts whatever each merge changed, as long as the main checkout is
on the base branch. A merge that only touches `web/` restarts the frontend. Anything else restarts
the backend, once no chat is working or waiting on you, so merges meanwhile share one restart. Docs
and `loc.svg` need neither.

**LOC plot.** Add `![Lines of code](loc.svg)` to a project's README and exo keeps that chart current.
It goes inside the commit it describes, on the base branch only: the pre-commit hook adds it to direct
commits, and a merge amends it into the commit being landed. Run `exo plot` to draw it right away. In a
monorepo each project gets its own, counting only commits that changed its total. The file adapts to
light and dark mode and is marked `linguist-generated`, so GitHub collapses it in diffs. Besides the total it
and the project page draw a line per language that ever reaches 2% of the total, with the rest as Other.

**Branch lanes.** Under the LOC chart on a project's page, on the same commit axis, each chat with
commits gets a lane: it forks from the base where the chat started and rejoins at the commit it landed
in, with a dot per landed commit. Open chats run to the right edge, closed ones are dashed, and merge
commits no chat made get lanes too. exo rebases chats, so a landed chat's fork point is estimated from
when the chat started. Click a lane to open its chat.

**History.** Chats live in `$EXO_HOME/history/history.sqlite` (normally `~/.exo/history/`),
outside source repositories. Images and raw resume artifacts live in private adjacent storage.
Startup migrates old `exo/logs` branches, verifying imported records and copied files before removing
the old worktree and branch. Private recovery copies preserve committed history and uncommitted files.
See [storage and recovery](../internal/app/history.md).

New chat commits carry a random `Exo-Chat` trailer. Project history links it to the local conversation;
it reveals no conversation contents, but commits sharing a reference can be grouped. Chat actions
export Markdown or JSONL text without tool payloads, attachments, context or raw sessions.

**Search.** **Search** in the sidebar (or **/**) ranks private conversations by keyword using SQLite
full-text search. Filter by project, status, agent, model and updated dates; filters work without
keywords. By default only merged, closed and imported chats appear. The last word matches as a
prefix while typing. Results open the matching message. Agents use the same search through `search`
and read ordered pages through `read_chat`, accepting a chat ID, opaque reference or commit hash.
Tool output is readable but excluded from keyword indexing. **Settings → Rules → Search** controls
agent result counts (5 by default) and the maximum per search (30).

**Limits.** **Settings → Rules → Limits** sets how long exo's own work may take and how much it keeps:
a check step, a `look` call and its steps, a GitHub clone, how long unclaimed proposals and held calls
are kept, and how many chats the Usage page lists. RunPod's default and largest disk and how long ssh
waits for a pod to boot sit with RunPod's other limits. A limit left at 0 in `config.json` uses the
default.

**Approvals.** One list of shell commands that agents run without asking, edited under **Settings →
Command approval**. It's built into the binary from `internal/app/allowlist.json` until you change it, then kept
as `allowlist` in `config.json`. Saving the defaults removes that override, so the list follows updates
to exo again. Claude Code receives it through `--settings`; pi checks it through the embedded
extension on every tool call. Codex uses native sandbox approvals and does not enforce this list.
Calls outside the configured policy stop at an approval card. Entries are command prefixes, so list subcommands where the bare command can do harm:
`git` would allow `git push`.

Each chat has a **Run approval classifier** switch in its header, on (blue) by default. Off (grey),
exo approves every shell command in that chat as soon as it's asked, including any already waiting.
Other tools still stop at a card. It takes effect at once, without restarting the agent.

**Ideating and implementing.** Every chat starts out ideating: agents read and discuss before edits.
Think and Build are workflow guidance; both use the same permissions, sandbox and approval policy. Approving a proposed plan enters Build for that task, then completion returns to Think.
Two buttons beside the reply box steer this: **Propose plans** asks for 1–3 approaches now, spread
from a focused fix to a structural improvement, and **Implement best idea** authorizes the agent to
go ahead on its own judgment. Either way the approval and its scope are recorded on the chat.

New chats default to **Auto**, choosing the roster agent with the most reported short-term quota remaining. Exhausted limits exclude an agent; unknown or expired readings fall back to roster order. The chat notice explains the selection, which stays fixed for that chat.

All agents offer choices through exo's own MCP tools, served at `/mcp`: `propose` for plans and `ask`
for clarifying questions, with 1–5 options each. Their own question and plan-approval tools are turned
off. The options show above the reply box. Pick one or more, add a note if you like, and send from the
box as usual, with images and tray items too. Picking a plan switches to implement, but only for that
task and without asking for plans again: once a turn ends with its work committed, the chat goes back
to ideating. While implementing, a turn can't end with uncommitted work.
A Claude Code `Stop` hook sends the agent back to commit once, and after that exo sends a follow-up
message, sharing the auto-fix limit. If an ideating turn changes files anyway, through a shell command,
the chat says so and leaves the decision to you. Merge doesn't depend on the mode, and ends the chat.

New chats get a change right away. An open Claude Code chat gets it when its agent next starts, after
`idle_minutes` idle or an exo restart. pi checks the current list for each tool call. **Always** on a
card isn't shared: Claude Code saves that exact rule to `.claude/settings.local.json`; pi remembers
the exact tool and input for the current process. Codex keeps exact
command approvals only in the current chat process; native sandbox grants apply once (permission
profiles last one turn), without modifying personal rules.

**Gateway.** exo's `/mcp` server also fronts outside services. exo keeps their keys in
`~/.exo/secrets.json`, makes the calls itself, and redacts the keys from logs, so agents never see
them. Each tool has a policy, changed under **Settings → RunPod**: it runs without asking, the
agent's harness asks, it is approved in exo, or it is hidden. A tool approved in exo doesn't run when
called. exo holds the call, the agent ends its turn, and a card in the chat and the queue shows what it
would do. Your harness's own auto-approval can't reach that card. Once you've approved or declined
every call the turn held, the approved ones run and the agent hears how each went. Replying without
deciding declines them. Browsers always send an Origin, so `/mcp` refuses any request that has one,
and no web page can call it. Each agent's MCP config carries a token for its chat, derived from exo's
API token, so `/mcp` refuses other programs too, and a gateway call or `look` knows which chat made it.

**RunPod.** Save an API key under **Settings → RunPod** and agents get `runpod_gpus`, `runpod_rent`,
`runpod_pods` and `runpod_stop`. A rental is approved in exo by default. Its card shows the GPU, the
price per hour, the hours it asked for and the most it can cost. exo terminates a pod when its hours run
out, at most the longest rental you set, and refuses a rental that could take today's spending past the
daily cap. A pod belongs to the chat that rented it: that chat doesn't expire while the pod runs,
closing it offers to stop the pod, and pods whose chat ended show in the top bar until you stop them
there or in settings. The top bar's RunPod column shows today's spending against the cap and what
running pods cost per hour.

Pods get exo's own key, `~/.exo/ssh/id_ed25519`, through the `PUBLIC_KEY` variable RunPod's images
read, so your account's SSH keys are left alone. Each pod has an alias, `runpod-<id>`, in
`~/.exo/ssh/config`, which exo includes from the top of `~/.ssh/config` the first time it rents one.
The alias's `ProxyCommand` is `exo pod-proxy <id>`. It asks exo where the pod is, waits while it
boots, then carries the connection, so `ssh`, `scp` and `rsync` work as soon as the rental is approved.
ssh commands go through command approval like any other.

**Hosted pages.** A project's `site/` folder is served at `http://<project>.localhost:<port>/`. That's
a separate origin from the app on purpose: pages an agent wrote must not be able to reach the API
that approves its actions. The API refuses other origins and hostnames. The site folder must be inside
the project, and links out of it are refused, so `exo.json` can't publish your home folder.

**Signing in.** The API needs the token in `~/.exo/token`, made on first start. `exo open` opens a link
that sets it as a cookie in your browser, once per browser, or you can paste it on the sign-in page.
Programs and agents on the same machine are on loopback too, so this, not the address, is what keeps
them from approving their own calls. No other page may frame the app (`frame-ancestors 'none'`), and
`~/.exo` is readable only by your account.

**Sandboxes.** Under **Settings → Rules → Sandbox** you choose where new Claude Code, Codex and pi chats run. On
this machine, as before, an agent can read anything your account can. In a Podman container, each
chat gets `exo-<chat id>`, which sees its worktree, the repo's git objects and refs, and nothing else.
The repo's git config, hooks and the files that point git elsewhere are mounted read-only, so an agent
can't plant something that runs when exo runs git out here, and exo's own git names each chat's git
folder outright. Claude Code, the pre-commit hook, exo's checks, worktree setup and `look`'s preview
all run inside, through a Linux build of exo that `make` puts beside `exo`. From inside, exo is only
reachable at `host.containers.internal`, for `/mcp`. The image comes from `sandbox/Containerfile`,
is built the first time it's needed, and is renamed when the file changes. Containers can't use your
Claude sign-in, so save a token from `claude setup-token` on that page. A chat keeps its sandbox, and
its container goes when the chat merges or closes. `idle_minutes` (15 by default) also stops idle
containers, using the same timeout as agent processes. Setup, checks, screenshots and live agent
approvals keep the container awake; the idle interval starts again when work finishes. exo checks
once a minute. The chat stays open, and the next message, check or preview starts the same container
and resumes saved agent sessions when needed, without rebuilding the image or reinstalling dependencies.
Worktree files, the container's writable layer and saved sessions stay; background servers,
in-memory state and `/tmp` do not. On macOS, the shared Podman VM stays running.
This is separate from `chat_lifetime_minutes`, which closes read, unanswered chats.
Previews inside must listen on `$HOST` (0.0.0.0).

Codex in a container uses the image's pinned Codex and a Codex home of its own,
`~/.exo/sandbox/<chat>/codex`, which keeps its threads for a reopened chat. It never sees your
`~/.codex`: exo refreshes your own ChatGPT login here and hands the container only short-lived access
tokens, through the app-server's `chatgptAuthTokens` login, which CLI 0.167 marks unstable and for
OpenAI's internal use, so a later CLI may break it. An API key or keyring login can't be passed in.
Codex's own sandbox can't run inside the container (bubblewrap can't mount there), so every turn,
ideating or not, runs with the container as its only boundary: commands reach the network, can write
the repo's shared git objects and refs, and run without a card unless Codex asks to go further.
`/tmp` is private to each container.

**Looking at pages.** Agents check a frontend with exo's `look` tool, not your browser, and Claude in
Chrome is off in every chat (`--no-chrome`). `look` runs the repo's `preview` command from `exo.json`
in the chat's worktree, with `$PORT` set and a throwaway `EXO_HOME`. Then it loads a path in headless
Chromium, runs up to 20 steps (click, fill, press, hover, wait, read) and returns a screenshot with
console errors and failed requests. exo's own command is `make && EXO_LISTEN=127.0.0.1:$PORT exec ./exo
serve`, which gives an empty exo. The preview restarts when the worktree changes, stops after 15 idle
minutes, and stops when its chat ends. An agent can pass a loopback `url` it started itself instead,
but never exo's own port, so a step can't click through your real chats. Both the preview and Chromium
run from exo's process, outside the agent's sandbox. The first look installs `playwright-core` into
`~/.exo/tools` under the dependency age rule, along with the headless Chromium that version pins.
Screenshots are saved with the chat's images and shown under the tool call.

Chat naming uses the selected **Small tasks** provider for every harness, including local agents.
The first message remains the title until naming succeeds. Naming tries at most twice; on startup,
unnamed historical chats are processed serially using their first nonempty human message.
Existing names stay intact. Select a local Small tasks provider to keep naming prompts on this machine.

**Model flows.** Besides agent turns, exo calls models for three transformations: speech to text
(dictation), context to a decision, and text to short text (small tasks, like naming a chat). Each is
one interface in `flows.go` with providers in three tiers: in the browser, on this machine, or a cloud
API. Pick one under **Settings → Models**, where each flow has its own page. A laptop with no GPU can
run every flow as an API call, and a local server is the same adapter with a different URL: hosted Jev
and a local Kev share the System One API, and OpenAI and llama.cpp or MLX servers share OpenAI's. Each
provider's URL and model can be changed there, and keys go in `~/.exo/secrets.json`, of which the page
only sees the last four characters. Every call is recorded in private SQLite history, shows
on the Usage page and counts toward the budget. **Try it** on each page runs the same input, a spoken
clip, a decision or a message to name, through two providers side by side with latency and cost.
Decisions default to Claude through your Claude Code sign-in, asked for a probability per option;
nothing in exo uses decisions yet.

**Dictation.** The mic button in a composer listens hands-free. Each stretch of speech, ended by a
pause of about 0.7 s, is transcribed and put in the draft at the cursor. Clicking the mic again stops
without sending. In **Settings → Models → Dictation**, record a shortcut with Ctrl, Alt / Option, or Meta /
Command: press it once to start and again to stop, finish transcription, and send the whole draft
with its attachments. No shortcut is enabled until recorded; Clear shortcut disables it. The shortcut
works while the app is focused and targets the focused or last-focused composer in split view (the
first composer if none has been focused). Failed transcription or an unavailable Send leaves the draft
for review instead. By default NVIDIA Parakeet TDT 0.6B v2 runs in the browser through `parakeet.js`
and ONNX Runtime Web, so audio never leaves the machine. Choosing Deepgram, OpenAI or a local
OpenAI-style server instead sends each clip to exo as 16 kHz samples, and exo sends it on as WAV
with the key. On macOS 26 or later with Apple silicon, **Apple speech (macOS 26+)** runs Apple's
SpeechTranscriber on the server's Mac for free. First use needs Xcode Command Line Tools with a
macOS 26 SDK and may download a language model; see [Apple speech setup](../web/src/speech/dictation.md#apple-speech-on-macos-26).
Parakeet downloads from Hugging Face the first time and stays in the
browser's IndexedDB: 1.2 GB for WebGPU with an fp16 encoder, or 650 MB for int8 on the CPU when the
GPU can't do fp16. The Dictation page picks the backend and can download or delete the model
ahead of time. Those settings belong to the browser, not exo. Threaded wasm needs a cross-origin
isolated page, so the app is served with COOP and COEP and can't load images or scripts from other
origins.

## Codex lifecycle and recovery

Codex uses bidirectional app-server JSONL over stdio, with one process per active chat, idle shutdown,
interrupt, native thread resume and explicit forks. Close/reopen retains the thread ID. Personal
Codex configuration is unchanged; MCP authentication uses child environment variables.
On this machine, every workflow mode uses workspace-write. In a container, both use the container as the boundary (see Sandboxes). exo retains its checked commits, bounded nudges, auto-fixes and checked merge flow.

Codex currently uses native sandbox approvals, not exo's command-prefix allowlist. In-sandbox
commands can run without a card, and this limitation is shown on every Codex chat. Native command,
file and network requests use the attention queue. Always remembers an exact command or permission
request only in the current process; file-change approvals remain single-use. Think and Build use the same approval behavior. The core still enforces bounded commit
nudges, checks and checked merges. Current README guidance is supplied before every turn.

Raw thread exports pass through the existing redactor, with inline images stored separately. If native
history disappears, exo starts a new thread from saved conversation text and displays a recovery
notice: tool state, reasoning and image fidelity can be lost. Usage saves cumulative baselines and
subtracts turn deltas, excluding cached input and reasoning subsets from double counting. Prices are
recorded only for exact model IDs with verified public rates; other costs remain explicitly unknown.

Verification on 2026-11-07 used Codex CLI 0.167.0 and a disposable repository: ideation → exo proposal
→ selected implementation → approval denial/allow → commit and checks → checked merge. The same
native thread survived an exo restart and close/reopen; an attached red image was identified correctly.
The Usage UI was inspected through exo look with separate agent quota fixtures. Automated tests use
fake processes only and cover ordering, effort reset, forks, missing threads, concurrent chats,
interruption, crashes, token baselines and redaction.

## pi lifecycle

See [the pi adapter](../agent/pi.md) for installation, approvals, session recovery and container credentials.

OpenCode is retired, and saved OpenCode chats and roster slots are no longer migrated.
