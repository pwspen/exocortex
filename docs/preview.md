# Preview and chat images

`exo preview snapshot` refreshes private `.exo/preview.json`; never commit it. It excludes
credentials, settings, sessions and attachments. `exo preview serve` seeds it on first use and
serves read-only display data over an independent clone, with no background workers.
The repo's headless `look` preview uses this automatically. A contained chat seeds from its
container's own EXO_HOME, which lists the repo's projects but no chats. When the source knows no
project for the repo, serve seeds an empty snapshot, so the page renders without data.

Agent Markdown images inside a chat worktree are captured into its saved image store; reads reject
paths and symlinks outside that worktree. Supported raster images are limited to 20 MiB each.
