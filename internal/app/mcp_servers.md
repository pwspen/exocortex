# MCP servers

exo gives every chat its own MCP server, `exo`, and a list of managed servers from **Settings →
Services → MCP servers**, kept as `mcp_servers` in `config.json`. Each entry has a name, a stdio
command or an HTTP URL, the projects it applies to (none means all) and the tools that run without
review. A nil list is the built-ins; an empty list is an explicit choice of none, and the page offers
the built-ins back. The one built-in is `playwright`, the managed browser, whose command runs
`exo playwright-mcp` (see `playwright.go`) and whose allowed tools are the routine browser calls.

A command may use `${exo}`, `${home}`, `${chat}`, `${dir}` and `${mcp}`: the exo binary where the
chat runs, exo's home there, the chat ID, the project folder in the worktree, and exo's MCP URL as
the chat sees it. `chatServers` resolves them per chat, so a contained chat gets the container's
paths. Commands run where the chat runs: a container can only start what its image holds, and a URL
on this machine's loopback is not reachable from one.

The core hands the resolved list to adapters as `agent.Chat.Servers`, and each adapter declares the
servers the way its harness takes them: Claude Code through `--mcp-config`, Codex through
`mcp_servers.<name>` settings, pi through `registerMcpServer` in the embedded extension. A repo's
own `.mcp.json` server with a managed server's name gives way to exo's. `preapprovedTool` in
`agent/` answers an allowed tool's call at once; every other call on a managed server is an `mcp`
Ask and goes through request review like any unrecognized MCP tool. Names are lowercase, never
`exo`, and unique. Saving changes what chats started from now on get; a running chat keeps the
servers and rules it began with.

Allowed tools are typed, not discovered: exo doesn't start a server to list its tools. Hiding tools
from agents and relaying a server through exo's gateway are left for later; see
[deferred work](../../docs/notes.md).
