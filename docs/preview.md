# Preview and chat images

Run `exo preview snapshot` in the host checkout to refresh the private export at
`.exo/preview/snapshot.json`. Keep the export out of Git. It excludes credentials, settings,
sessions and attachments. Container chats can read the repository's export directory through
a read-only mount. Restart the preview after a refresh to load the new snapshot. Containers
created before this mount was introduced need to be recreated once. Run the refresh command
again to make older `.exo/preview.json` exports available to containers.

`exo preview serve` serves read-only display data over an independent clone, with no background
workers. On the host it can load the older export or seed a snapshot on first use. In containers
with no export it prints the host refresh command and starts with project metadata and empty history.

To inspect a page, start the repo’s `exo.json` preview command in the worktree with `PORT` set to a
free loopback port. Open that URL in Playwright MCP. Stop the preview process when done. For exo
itself the preview command builds and runs `exo preview serve`.

Claude Code, Codex and pi run Playwright as a local MCP server in the chat’s environment: it is the
built-in entry of the managed [MCP servers](../internal/app/mcp_servers.md). Routine calls such as
navigating, inspecting the page, clicking and reading console output are its tools that run without
review. Calls that evaluate or run arbitrary code require review. The server uses a
headless Chromium with an isolated profile and blocks direct navigation to the exo service port.
The first host launch installs the pinned MCP package and its browser under `~/.exo/tools/playwright`
using the dependency age policy. The container image includes the same version and its system
libraries. Existing containers keep their image and may need to be recreated if they lack those
libraries. Screenshots go to the agent and, by default, to the chat’s directory under
`$EXO_HOME/playwright`. Agents can attach a worktree screenshot in Markdown to show it in chat.

Agent Markdown images inside a chat worktree are captured into its saved image store; reads reject
paths and symlinks outside that worktree. Supported raster images are limited to 20 MiB each.
