# agent

The adapters that drive coding agents, one file each, and the contract between them and the rest of
exo, in `agent.go`. The core is the kernel and these are its drivers.

Rules:

- An adapter reaches the core only through `Host`. This package never imports the core, and the
  compiler holds it to that.
- The core reaches an adapter only through `Runner` and `Kind`. It never branches on an agent's
  name: a difference the core has to know about becomes a `Kind` field or a `Runner` method.
- Adding an agent means a new file here and an entry in `Kinds`. The UI gets the agents, their names
  and model hints from the API, so it needs no change.
- An adapter gets an `agent.Chat`, not the core's chat: only what driving the agent needs.
- Claude Code's session import (`internal/app/sessions.go`) reads Claude's own files, so it uses
  `ClaudeTranscript` and `ToolText` from here.
- Tests use `fakeHost` in `agent_test.go`, and never start a real agent.

For pi protocol, approval and authentication changes, read [pi.md](pi.md).

For Codex protocol, authentication and sandbox changes, read [codex.md](codex.md).

`DefaultEffort` reports the effective default when discoverable, or empty when unknown; never guess a level.

Chat naming belongs to the core and uses the configured Small Tasks flow for every adapter.
`Runner.Text` owns isolated one-off text requests and usage, with no project session.
See [text requests](text.md) for adapter constraints.

Think and Build are workflow states only: permissions, sandbox boundaries and approval prompts
use the same configured policy in both modes.
