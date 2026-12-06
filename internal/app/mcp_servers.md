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

## Servers on Home

A server with `host` set runs on Home instead, exo's own machine, for a program that lives there,
like a desktop app. exo starts one process per server on first use (`mcp_relay.go`), in exo's home
folder, with only `${exo}` and `${home}` filled in since the process is shared by every chat, and
fronts it at `POST /mcp/servers/<name>` with the same streamable-HTTP shape and chat tokens as
`/mcp`. A chat gets it as a URL with its token, so containers reach it through
`host.containers.internal` like exo's own server. exo does the MCP handshake once and answers each
client's `initialize` from the server's result, swallowing their `initialized` notification; request
ids are rewritten so clients can't collide. Requests from the server, such as sampling, get a
method-not-found error. A changed command restarts the process; one that exits fails the calls
waiting on it and starts again on the next call. A chat may only reach servers its project has.
Chat tokens are stripped from the process environment, and the process gets EOF on stdin when exo
stops, which MCP servers take as their cue to exit.

The core hands the resolved list to adapters as `agent.Chat.Servers`, and each adapter declares the
servers the way its harness takes them: Claude Code through `--mcp-config`, Codex through
`mcp_servers.<name>` settings, pi through `registerMcpServer` in the embedded extension. A repo's
own `.mcp.json` server with a managed server's name gives way to exo's. `preapprovedTool` in
`agent/` answers an allowed tool's call at once; every other call on a managed server is an `mcp`
Ask and goes through request review like any unrecognized MCP tool. Names are lowercase, never
`exo`, and unique. Saving changes what chats started from now on get; a running chat keeps the
servers and rules it began with.

Allowed tools are typed, not discovered: exo doesn't start a server to list its tools. Hiding tools
from agents is left for later; see [deferred work](../../docs/notes.md).
