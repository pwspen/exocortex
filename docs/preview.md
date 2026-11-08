# Preview and chat images

`exo preview snapshot` refreshes private `.exo/preview.json`; never commit it. It excludes
credentials, settings, sessions and attachments. `exo preview serve` seeds it on first use and
serves read-only display data over an independent clone, with tasks paused and no background workers.
The repo's headless `look` preview uses this automatically.

Agent Markdown images inside a chat worktree are captured into its saved image store; reads reject
paths and symlinks outside that worktree. Supported raster images are limited to 20 MiB each.
