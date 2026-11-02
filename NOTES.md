# Notes

Decisions to revisit, and what was deliberately left out.

## Multiple machines (deferred)

The backend and UI are separate on purpose, so this stays possible. Today `listen` must be a
loopback address. When it comes back, look at Herdr's model first: connect over SSH, keep a
server per machine, show unreachable machines dimmed. Resume across machines needs the worktree
recreated from a pushed `exo/chat/*` branch as well as the restored transcript.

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

Approvals and questions use the stdio control protocol from the Agent SDK. It works on 2.1.302
but isn't a documented public format, so test it after upgrades. The fallback is
`--permission-prompt-tool` with a small MCP server.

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

Relaunch is a person's button. Agents shouldn't run `setup-service.sh`: it would stop the chat doing
it. Rollback covers a build that won't start, not one that starts and misbehaves. For that, fall back
to Claude Code in a terminal. The UI has no per-chat preview, so frontend changes only show after a
merge and relaunch. It would need a second exo running from the worktree.

## Importing chats

Session files are Claude Code's internal format, so check the import after upgrades. Sessions from
folders that no longer exist only match if they were inside the repo's path.

## Not built yet

- Highlight-to-fork and forking chats (`--fork-session` works; there is no UI).
- Question and task classification.
- Attaching non-image files.
- Running a repo's dev server. Hosted sites are static for now.
- Per-chat previews of hosted sites.
- Browser notifications for the attention queue.
- Retention and cleanup for branches of closed chats.
