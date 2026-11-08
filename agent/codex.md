# Codex adapter

Codex requires CLI 0.167 or newer with the v2 app-server protocol. On the host it uses the person's
existing login. In a container it has its own Codex home and gets only access tokens, never the
refresh token. Tokens reach only the child environment or its stdin. On the host, never replace its
sandbox with full access to avoid an approval problem; only a contained chat, whose container is the
boundary, runs as `externalSandbox`.
`model/list` supplies efforts and the explicit model default, including when an override is cleared.
Fixtures run this test binary as a fake app-server and never invoke a real agent.
Native sandbox approval requests reach the attention queue; the exo command allowlist is not enforced.

