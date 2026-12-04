# One-off text requests

`Runner.Text` takes a context, model, system instruction and prompt and returns text and one call's
usage. It never calls Host or creates an exo chat, worktree, approval card or saved conversation.
The core selects the adapter from a roster entry. Keep adapter names and credential handling out
of flow orchestration. New adapters implement this method along with conversation support.

Each CLI runs in a temporary empty directory that is removed afterward. Cancellation kills the
whole process group, including native children of Node launchers. Stderr stays private because
login helpers and personal plugins may print credentials there. Process failures suggest checking
the CLI login and selected model without copying stderr into logs. A Claude run that fails but
still prints an error result, such as an expired login, reports that result instead.

Claude reads print JSON events for the result and subscription quota snapshot with tools, MCP and settings sources disabled and no saved
session. pi uses print JSON events with tools, extensions, MCP, skills, prompt templates and context
files disabled and no saved session. Both return the CLI's usage and subscription/API attribution.

Codex uses ephemeral `exec --json`, saved CLI authentication and a read-only native sandbox, never
full access. It ignores user configuration, disables project guidance, shell execution, multi-agent,
apps, skills, Code Mode, JS REPL, browser/computer use and web search. Any reported tool activity
fails the text request. Native sandbox restrictions still apply to residual built-in tools; the
CLI does not offer a blanket no-tools flag. `login status` determines subscription/API attribution
without reading credentials. Cached input is separated from input and priced from the same
models.dev catalog as chats, or left unknown rather than invented. Requests leave the model's
reasoning effort at its native default.

Tests put fake CLI entry points on PATH and exercise arguments, isolation, cancellation, replies,
usage and failures. Never invoke a real agent in tests.
