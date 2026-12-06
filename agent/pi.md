# pi adapter

Requires pi 1.4 or newer. Each chat runs one RPC process, on the host or in its selected sandbox.
Install the pinned version with `npm install -g --ignore-scripts @earendil-works/pi-coding-agent@1.4.0`.
Sign in with pi and use `pi --list-models` for provider/model roster entries; custom and local
providers belong in pi's models.json. Credentials and provider names are not imported from OpenCode.

The embedded extension registers exo and the chat's managed servers, from `EXO_PI_MCP_SERVERS`, as
direct MCP servers and sends tool calls back as extension dialogs. Reads, worktree edits, trusted
command prefixes and a managed server's allowed tools run without review. Other requests use the attention queue. Shell substitution, most redirection
and commands outside the built-in prefixes require approval. User decisions apply to a single call.

Sessions are pi's JSONL files. Resume and fork use those files; a missing session starts fresh with
exo's saved conversation text. Cost and tokens come from assistant message usage, grouped by model.
OAuth logins count as subscription; pi reports no subscription quota. Thinking levels and the
effective default come from a throwaway RPC process. Clearing an override resumes in a new process.

Contained chats get a private pi directory and only the provider's resolved key in EXO_PI_KEY, never
the host refresh token. The agent shell can read that key. It is resolved when the process starts;
if a short-lived key expires, restarting the process resolves it again. Switching providers restarts
the process to resolve the new key. No automatic refresh protocol is implemented.

Fake-process tests exercise RPC, approvals, recovery and container setup without a real model.
Earlier live checks used pi 1.4.0 for tools, MCP naming and bearer auth, and a model turn in a
standalone container. A complete exo chat in Podman remains unverified.
