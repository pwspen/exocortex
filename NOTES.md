# Notes

Decisions to revisit, and what was deliberately left out.

## Multiple machines (deferred)

The backend and UI are separate on purpose, so this stays possible. Today `listen` must be a
loopback address. When it comes back, look at Herdr's model first: connect over SSH, keep a
server per machine, show unreachable machines dimmed. Resume across machines needs the worktree
recreated from a pushed `exo/chat/*` branch as well as the restored transcript.

## New projects

New projects are local only. Creating the GitHub repo too (`gh repo create`) and starting from a
template are left out until there's a need; exo never pushes anything.

## Log sharing

All repos stay private for now, and exo never pushes anything. Long term, add a per-project
toggle for whether `exo/logs` may be pushed or shared. Check the remote's visibility first.

## Redaction

Pattern and literal matching only. It can miss a secret with no recognizable shape, and images
aren't scanned at all. Secrets are only removed from what gets written to the logs: the agent's
own session store and the live UI still have them until the chat reloads.

## Resume

- Claude Code: resumes natively. If its transcript is gone, the redacted copy from the logs is
  put back, so the agent sees `[REDACTED]` and image placeholders.
- OpenCode: has no import, so a lost session starts fresh with the log pasted in. Janky, on purpose.

## Claude Code control protocol

Approvals use the stdio control protocol from the Agent SDK. It works on 2.1.302
but isn't a documented public format, so test it after upgrades. The fallback is
`--permission-prompt-tool` with a small MCP server.

## exo's MCP tools

`propose` and `ask` don't block. They return at once with a proposal id, and exo claims the options
from the tool output when the turn ends. Waiting inside the call would hit each harness's MCP timeout,
lose the question on an exo restart, and mean switching modes mid-turn. The cost is one extra turn per
answer, on a warm cache. OpenCode 2 calls MCP tools from inside its `execute` tool and reads remote
servers from `mcp.servers`, so check both after OpenCode upgrades. A proposal nobody claims within a
day, from a stopped turn for example, is dropped.

`look` names its chat by the `dir` argument, because OpenCode shares one server, and so one MCP URL,
across chats. Its screenshot is found by a reference in the tool output, like a proposal, since the
adapters replace the streaming message wholesale. Previews run in their own process group but aren't
tied to exo's life, so a crashed exo leaves them running until something kills them. A preview of exo
starts empty: copying real projects into it would let steps merge or start agents on real repos.

## Gateway and RunPod

- A secret in `~/.exo/secrets.json` (mode 0600) is out of the agent's environment, worktree, config
  and logs. On the host sandbox agents run as the same Unix user, so one determined to read the file
  can; in a container they can't. Secrets aren't in the OS keyring yet (see Sandboxes). The SSH key matters less: it only opens pods exo rented,
  and each is terminated within hours.
- The plan was an `ssh-agent` socket for agents. An `IdentityFile` in the alias does the same job
  here, since the agent could read the key file just as well as use a socket.
- A held call is claimed from the turn's tool output, like a proposal. That works in both harnesses
  without knowing which chat made the MCP request. A tool that runs at once gets no chat, so a
  rental switched to "runs without asking" belongs to no chat and shows as orphaned.
- Pods are terminated, not stopped. A stopped pod still pays for its disk, and nobody would remember
  it. Network volumes and templates are left out until a real job needs them.
- RunPod's billing is bucketed by UTC day and lags by minutes, so "today" and the cap are
  approximate. exo reads it at most every five minutes.
- RunPod's own MCP server is skipped: it acts with the full key, and has no approval step besides
  the harness's. Proxying other upstream MCP servers through the gateway, with exo adding the
  credentials, is the next step once a second integration wants it.

## Login rules

exo runs the unmodified `claude` binary and never reads its credentials. Keep it that way. If
exo is ever distributed, each user signs in themselves or brings an API key. Recheck Anthropic's
legal and compliance page before any release.

## Local models

Register a local server as an OpenCode provider and add a roster slot. The provider shows up in
`opencode models`, but no local model has run through exo yet. OpenCode also needs a restart to
see a new provider, because it runs detached. Plan: llama.cpp's `llama-server` first, run with
`--jinja`, with a tested build pinned. vLLM only makes sense on a dedicated GPU machine shared by
several agents.

## Subagent model

It applies to Claude Code chats only, and uses `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`, which needs
Claude Code 2.1.257 or later. OpenCode's equivalent hasn't been checked for version 2.2.1.

Subagents start with no context, so their caching is poor: in one sample they wrote about 0.6 tokens
to cache per token read, against 0.05 for the main agent. The agent guide asks agents not to use them
for small lookups.

## Context cost

- `--disable-slash-commands` drops every skill, built-in ones like code review included, so it's
  skipped when the repo has its own skills. There is no flag to drop only account-synced ones.
- The file map finds symbols with a regex per language: Go, TypeScript and JavaScript, Python and
  Rust. Other code files show a line count only. Tests are left out. Line numbers are as of sending.
- Not built yet: tray items pinned per project, choosing README sections per message, and dragging
  in a summary of an earlier chat.
- The expired-cache warning assumes Claude Code's 1-hour cache, and only Claude chats report their
  prompt size.

## README stack

- Claude Code's hook only sees file tools, so a folder reached through a shell command gets no
  context until a file tool touches it.
- The OpenCode links exist from chat start, so a README an agent creates or a repo's own
  `AGENTS.md` isn't linked. Editing through a link changes the real README, which is fine.
- The stale warning is a simple line count. It says nothing about whether the README is wrong.

## LOC plot

- `git commit <path>` commits the new plot but leaves `loc.svg` showing as modified, because git
  keeps a separate index for that commit. The next commit clears it.
- `git commit --no-verify` skips the plot, so it lags until the next normal commit.
- Dark mode uses a CSS media query, which follows the system setting. The panel is opaque so it
  stays readable if a site's theme differs. Check this on GitHub once a real repo uses it.
- It's a static image, so there's no hover. The latest value is labeled instead.

## Self-hosting

Restarting is a person's button, or a merge. Agents shouldn't run `setup-service.sh`: it would stop
the chat doing it. Rollback covers a build that won't start, not one that starts and misbehaves. For
that, fall back to Claude Code in a terminal. The UI has no per-chat preview, so frontend changes only
show after a merge and restart. It would need a second exo running from the worktree.

The frontend is rebuilt and swapped in, not hot-reloaded. The esbuild build takes well under a second,
so a dev server with HMR wouldn't be noticeably faster and would be one more process to run. A swapped
frontend lasts until the next backend restart, whose binary embeds one at least as new.

A pending backend restart counts chats waiting on a permission prompt as busy, since the agent is
still running. One left unanswered holds the restart until you answer it or restart by hand.

## Importing chats

Session files are Claude Code's internal format, so check the import after upgrades. Sessions from
folders that no longer exist only match if they were inside the repo's path.

## Usage

- `total_cost_usd` and `modelUsage` in Claude Code's `result` are cumulative and survive `--resume` and
  `--fork-session`; only `usage` is per turn. exo compares `modelUsage` with the last reading saved in
  `chat.json`, because it also covers subagents. These fields are undocumented, so check after upgrades.
- A resumed chat with no saved reading, which means forks and chats from before this, can't tell old
  usage from new. Its first turn records tokens from `usage` for the main model at a cost of $0, so one
  turn goes uncounted instead of a whole session being counted twice.
- Totals from before `usage.jsonl` can be too high, since resumes used to add the session's cost again.
  They appear as one turn at the chat's last update.
- Quota comes from `rate_limit_event`, on Claude Code 2.1.302. The `rejected` status behind "Out of
  quota" hasn't been seen for real yet. Paid overage on a subscription isn't counted as billed.
- A ChatGPT login through OpenCode is untested. It would count as API at $0, and OpenCode shows no quota.
- Work done in Claude Code outside exo uses the same quota. The percentages include it, the dollar
  and token totals don't.

## Dictation

- Next is an online engine like Deepgram, as a second `Engine` in `web/src/stt.ts`. Streaming would
  show words while you speak, which per-clip transcription can't.
- Voice detection is a level threshold over a tracked noise floor. Silero VAD would ignore keyboards
  and fans better, at a few MB of wasm.
- Parakeet takes no prompt, so identifiers come out as words ("use effect"). Matching those against
  the file map after transcription would fix most of them.
- exo could serve the model files from `~/.exo` instead of each browser fetching them from Hugging
  Face.
- No push-to-talk hotkey yet.
- `parakeet.js` falls back to jsdelivr for ORT's wasm unless `wasmPaths` is set; `parakeet.ts` sets it.

## Not built yet

- Highlight-to-fork and forking chats (`--fork-session` works; there is no UI).
- Question and task classification.
- Attaching non-image files.
- Running a repo's dev server. Hosted sites are static for now.
- Per-chat previews of hosted sites.
- Browser notifications for the attention queue.
- Retention and cleanup for branches of closed chats.

## Sandboxes

- Only Podman is tested, on macOS. Docker needs `docker` as the tool and `--user` in place of
  `--userns=keep-id`. On Linux, `--userns=keep-id` is set but untested. Windows would go through WSL2.
- An OS sandbox (macOS `sandbox-exec`, Linux bubblewrap) would be a third adapter in `sandbox.go`.
- Codex in a container runs without its own sandbox, since bubblewrap can't mount in Podman's
  containers; `use_legacy_landlock` and loosening the container were left untested. Its sign-in uses
  an app-server login type marked internal-only; if it goes, an API key secret is the fallback.
- OpenCode stays on the host: its one server serves every chat, so containing it means a server per
  chat or one container with every worktree.
- One image holds every toolchain exo checks. Per-repo images, from the languages a repo uses, come
  next; the Containerfile is where that grows.
- Inside, the agent can still move any branch, since `refs/` is writable for its commits. Merges
  land through exo, so a moved base would show up there.
- On macOS, Podman's VM forwards `host.containers.internal` to every port on your loopback, so other
  local servers are reachable from containers. exo's own API and MCP need tokens; others don't.
- The container's Claude token is readable by its agent, since Claude Code needs it. It only signs
  in to Claude.
- Left for later chats: secrets in the OS keyring, approving an imported repo's `.mcp.json` and
  `.claude` hooks before loading them, pinning RunPod pods' host keys, and a Linux/WSL2 service in
  `setup-service.sh`.
