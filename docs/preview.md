# Preview and chat images

`exo preview snapshot` refreshes private `.exo/preview.json`; never commit it. It excludes
credentials, settings, sessions and attachments. `exo preview serve` seeds it on first use and
serves read-only display data over an independent clone, with no background workers.
When the source knows no project for the repo, serve seeds an empty snapshot.

To inspect a page, start the repo’s `exo.json` preview command in the worktree with `PORT` set to a
free loopback port. Open that URL in Playwright MCP. Stop the preview process when done. For exo
itself the preview command builds and runs `exo preview serve`.

Claude Code, Codex and pi run Playwright as a local MCP server in the chat’s environment. Routine calls such as navigating, inspecting the page, clicking and reading console output use the
managed browser policy. Calls that evaluate or run arbitrary code require review. The server uses a
headless Chromium with an isolated profile and blocks direct navigation to the exo service port.
The first host launch installs the pinned MCP package and its browser under `~/.exo/tools/playwright`
using the dependency age policy. The container image includes the same version and its system
libraries. Existing containers keep their image and may need to be recreated if they lack those
libraries. Screenshots go to the agent and, by default, to the chat’s directory under
`$EXO_HOME/playwright`. Agents can attach a worktree screenshot in Markdown to show it in chat.

Agent Markdown images inside a chat worktree are captured into its saved image store; reads reject
paths and symlinks outside that worktree. Supported raster images are limited to 20 MiB each.
