# Notes

Decisions to revisit, and what was deliberately left out.

## Multiple machines (deferred)

The backend and UI are separate on purpose, so this stays possible. Today `listen` must be a
loopback address; a phone reaches it through a proxy on the same machine (`public_host`, see the
guide), which keeps that true. When it comes back, look at Herdr's model first: connect over SSH, keep a
server per machine, show unreachable machines dimmed. Resume across machines needs the worktree
recreated from a pushed `exo/chat/*` branch as well as the restored transcript.

## Voice from a phone

The voice-shaped API exists: `say`, `next` and `brief` under `/api/voice/`, a per-client cursor and a
scoped token, driven from a Siri Shortcut (see `internal/app/voice.md`). Untested on a real phone as
of November 2026: how long Shortcuts lets Get Contents of URL wait, and how many loop iterations Siri
tolerates before dropping the session; `next` caps its wait at 30 seconds for that reason. Next steps:
Web Push to the installed web app so AirPods announce replies without polling (whether iOS announces
a web app's pushes is untested); a push-to-talk page using the Media Session API so an earbud press
records; a browser interrupt phrase and audio cues beside the send codeword. A web page can't keep
the microphone open in the background on iOS, so always-listening is out; Siri Shortcuts give wake
word, dictation and speech without exo carrying a speech runtime. Server-side speech (Whisper in,
`say` out) would reverse the Dictation decision below and needs its own design. The browser composer
still does its own codeword stripping and picks; routing it through `say` too would make keyboard,
laptop dictation and phone identical, and matters once exo runs on another machine.

## New projects

New projects can also become private GitHub repos. Starting from a template is left out until
there's a need. exo only pushes a project's base branch, and only with sync on, which is limited to
repos owned by the signed-in `gh` account; public ones push only from the Push button. Diverged bases
are never merged automatically.

## Log sharing

Sharing uses explicit conversation exports. Direct publishing and sharing raw sessions or attachments
remain deferred; private history never becomes a source-repository branch.

## Redaction

Pattern and literal matching only. It can miss a secret with no recognizable shape, and images
aren't scanned at all. Secrets are only removed from what gets written to the logs: the agent's
own session store and the live UI still have them until the chat reloads.

## Resume

- Claude Code: resumes natively. If its transcript is gone, the redacted copy from the logs is
  put back, so the agent sees `[REDACTED]` and image placeholders.
- pi: a missing session starts fresh with the saved conversation text. See [adapter limits](../agent/pi.md).

## Claude Code control protocol

Approvals use the stdio control protocol from the Agent SDK. It works on 2.1.302
but isn't a documented public format, so test it after upgrades. The fallback is
`--permission-prompt-tool` with a small MCP server.

## exo's MCP tools

`propose` and `ask` don't block. They return at once with a proposal id, and exo claims the options
from the tool output when the turn ends. Waiting inside the call would hit each harness's MCP timeout,
lose the question on an exo restart, and mean switching modes mid-turn. The cost is one extra turn per
answer, on a warm cache. A proposal nobody claims within a day, from a stopped turn for example, is dropped.

## Managed MCP servers

A server with a loopback URL only reaches chats on Home; the relay could front HTTP servers too, so
container chats reach an app that offers a `localhost` URL rather than a command. Hiding a tool from agents needs each harness's own switch (Claude Code's disallowed
tools, Codex's per-server tool settings) and isn't offered yet. The relay for servers on Home answers
each client's `initialize` from one handshake and refuses requests from the server; a server that
needs sampling or elicitation would need the relay to route those to the calling chat.

## Gateway

Secrets are stored in the owner's private exo home. Host agents share the same Unix account.
Container chats reach services through the gateway and receive scoped tools. A future OS-keyring
integration could move the user's service keys out of files. A second external integration may
need a relay that adds credentials to a vendor's own MCP server.

## Login rules

exo runs the unmodified `claude` binary and never reads its credentials. Keep it that way. If
exo is ever distributed, each user signs in themselves or brings an API key. Recheck Anthropic's
legal and compliance page before any release.

## Local models

Register a local server in pi's models.json and add a provider/model roster slot. No local model
has run through exo yet. Plan: llama.cpp's `llama-server` first, run with
`--jinja`, with a tested build pinned. vLLM only makes sense on a dedicated GPU machine shared by
several agents.

## Subagent model

It applies to Claude Code chats only, and uses `CLAUDE_CODE_SUBAGENT_MODEL_FORCE`, which needs
Claude Code 2.1.257 or later.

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
- The AGENTS.md links exist from chat start, so a README an agent creates or a repo's own
  `AGENTS.md` isn't linked. Editing through a link changes the real README, which is fine.

## LOC plot

- Counting moved to scc, so comments no longer count and totals dropped. The per-blob cache it
  replaced counted every commit; trees are now sampled, at most about 400 a history.
- `.gitattributes` `linguist-vendored` and `linguist-generated` are no longer read. exo's own path
  rules and scc's generated-file markers decide.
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

## Event ledger

Only the backend reads the ledger so far: the History page's Usage, Commits and Friction plots
still have their own queries. Next is one series endpoint feeding all three, then the ratios
(corrections and tokens per landed commit, check failures per merge) and a cross-project
rollup as exo's own score. Check runs started by the Settings page and import aren't recorded;
only merge-time and turn-time runs are.

## Friction

The History tab's Friction chart counts three kinds of correction that history already records.
Not counted yet, because nothing persists them: chats the person reopened (Reopen leaves no dated
mark on the chat), turns the person stopped, repeated instructions (a person restating an earlier
message, which needs a small-model comparison), and reverts of merged commits (countable from git
across projects). Friction per landed commit across all projects, as exo's own score, and a periodic
automatic friction review per project, are the next steps once the counts have been watched for a
while. Authorization that loosens while the person is present needs a presence signal first; recent
composer activity and voice route calls are the candidates.

## Importing chats

Add a shared importer for chats created outside exo by Claude Code, Codex and pi. Keep each
adapter responsible for reading its own session format, with shared project matching, preview,
redaction and deduplication before saving to private history.

## Usage

- `total_cost_usd` and `modelUsage` in Claude Code's `result` are cumulative and survive `--resume` and
  `--fork-session`; only `usage` is per turn. exo compares `modelUsage` with the last reading saved in
  the chat snapshot, because it also covers subagents. These fields are undocumented, so check after upgrades.
- A resumed chat with no saved reading, which means forks and chats from before this, can't tell old
  usage from new. Its first turn records tokens from `usage` for the main model at a cost of $0, so one
  turn goes uncounted instead of a whole session being counted twice.
- Totals from before `usage.jsonl` can be too high, since resumes used to add the session's cost again.
  They appear as one turn at the chat's last update.
- Quota comes from `rate_limit_event`, on Claude Code 2.1.302. The `rejected` status behind "Out of
  quota" hasn't been seen for real yet. Paid overage on a subscription isn't counted as billed.
- pi reports no subscription quota. Container key refresh requires restarting its process.
- Work done in Claude Code outside exo uses the same quota. The percentages include it, the dollar
  and token totals don't.

## Dictation

Removed: the OS's own dictation types into any field, exo's composer included, and the send
codeword works on whatever lands in the draft, so exo carries no speech runtime.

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
  `--userns=keep-id`. On Linux, `--userns=keep-id` and the network flags in `podman_network.go` are
  chosen per Podman's rootless network command but haven't run on a real Linux host yet; the setup
  probe reports a container that can't reach exo. Windows would go through WSL2.
- An OS sandbox (macOS `sandbox-exec`, Linux bubblewrap) would be a third adapter in `sandbox.go`.
- Codex in a container runs without its own sandbox, since bubblewrap can't mount in Podman's
  containers; `use_legacy_landlock` and loosening the container were left untested. Its sign-in uses
  an app-server login type marked internal-only; if it goes, an API key secret is the fallback.
- One image holds every toolchain exo checks. Per-repo images, from the languages a repo uses, come
  next; the Containerfile is where that grows.
- Inside, the agent can still move any branch, since `refs/` is writable for its commits. Merges
  land through exo, so a moved base would show up there.
- On macOS, Podman's VM forwards `host.containers.internal` to every port on your loopback, so other
  local servers are reachable from containers. exo's own API and MCP need tokens; others don't.
- The container's Claude token is readable by its agent, since Claude Code needs it. It only signs
  in to Claude.
- Left for later chats: secrets in the OS keyring, approving an imported repo's `.mcp.json` and
  `.claude` hooks before loading them, pinning RunPod pods' host keys, and a WSL2 service in
  `setup-service.sh`.
