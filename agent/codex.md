# Codex adapter

Codex requires CLI 0.167 or newer with the v2 app-server protocol. On the host it uses the person's
existing login. In a container it has its own Codex home and gets only access tokens, never the
refresh token. Tokens reach only the child environment or its stdin. On the host, never replace its
sandbox with full access to avoid an approval problem; only a contained chat, whose container is the
boundary, runs as `externalSandbox`.
`model/list` supplies efforts and the explicit model default, including when an override is cleared.
Fixtures run this test binary as a fake app-server and never invoke a real agent.
Native sandbox approval requests reach the attention queue; the exo command allowlist is not enforced.

## MCP confirmations

The child process receives per-tool MCP approval modes from `Host.Allowed`, scoped to exo's server.
Preapproved tools can reach exo without a second harness prompt; this does not approve their effects:
`host_run` still creates its held approval card, and queue capture still needs human authorization.
Playwright runs as a separate stdio MCP server and follows native tool approval. Process configuration
is refreshed when the agent next starts; personal Codex settings are untouched.

Codex's structured `mcpServer/elicitation/request` tool confirmations and legacy
`item/tool/requestUserInput` MCP confirmations use the attention queue. They are permission cards,
never shell commands, so the chat's command auto-approval switch cannot accept them.
Structured confirmations for currently preapproved exo tools may pass immediately. Other servers
do not inherit that policy. Always remembers only the same server, tool and supplied arguments in
the current process; legacy confirmations lack that identity and remain single-use.
Resolved, interrupted and completed requests expire. General input forms, sign-in challenges and
model questions are not MCP tool approvals and are rejected explicitly; agents use exo's `ask`.
## Model discovery

Successful model catalogs are shared for five minutes across model, effort-level and default-effort
queries, including creation-time validation. Concurrent discovery shares one app-server launch;
failed discovery is retried on the next request. Chat sessions still start their own app-server and
read its current catalog.
