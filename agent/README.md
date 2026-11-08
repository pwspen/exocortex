# agent

The adapters that drive coding agents, one file each, and the contract between them and the rest of
exo, in `agent.go`. The core is the kernel and these are its drivers.

| file | what |
|---|---|
| `agent.go` | `Kinds`, `Runner`, `Host`, and the types both sides share: `Chat`, `Event`, `Msg`, `Turn`… |
| `claude.go` | the `claude` binary in stream-json mode, over stdio |
| `codex.go` | one Codex app-server per chat, bidirectional JSONL/stdio; native threads and model catalog |
| `codex_policy.go` | process-local MCP configuration, version validation and each turn's sandbox policy |
| `codex_auth.go` | a contained chat's sign-in: access tokens from the person's own login, refreshed here |
| `opencode.go` | one detached OpenCode server, over its HTTP API |

Rules:

- An adapter reaches the core only through `Host`. This package never imports the core, and the
  compiler holds it to that.
- The core reaches an adapter only through `Runner` and `Kind`. It never branches on an agent's
  name: a difference the core has to know about becomes a `Kind` field or a `Runner` method.
- Adding an agent means a new file here and an entry in `Kinds`. The UI gets the agents, their names
  and model hints from the API, so it needs no change.
- An adapter gets an `agent.Chat`, not the core's chat: only what driving the agent needs.
- Claude Code's session import (`sessions.go`) reads Claude's own files, so it uses
  `ClaudeTranscript` and `ToolText` from here.
- Tests use `fakeHost` in `agent_test.go`, and never start a real agent.

Codex requires CLI 0.167 or newer with the v2 app-server protocol. On the host it uses the person's
existing login. In a container it has its own Codex home and gets only access tokens, never the
refresh token. Tokens reach only the child environment or its stdin. On the host, never replace its
sandbox with full access to avoid an approval problem; only a contained chat, whose container is the
boundary, runs as `externalSandbox`.
`model/list` supplies efforts and the explicit model default, including when an override is cleared.
Fixtures run this test binary as a fake app-server and never invoke a real agent.
Native sandbox approval requests reach the attention queue; the exo command allowlist is not enforced.

`DefaultEffort` reports the effective default when discoverable, or empty when unknown; never guess a level.

Chat naming belongs to the core and uses the configured Small Tasks flow for every adapter.

Think and Build are workflow states only: permissions, sandbox boundaries and approval prompts
use the same configured policy in both modes.
