# Project commands

A project's commands are tasks in its [mise](https://mise.jdx.dev) config, `mise.toml` in the
project folder or the repo root. One named verb is what you type at a shell, what the agent reads
in the repo, and what exo runs and supervises, so the three never drift. The same manifest can pin
the project's tools and env, which is why mise rather than a bare task runner: the file exo reads
for commands today is the one that can describe a per-project toolchain later.

A task is plain shell. Nobody who clones the repo needs mise to use it: `mise tasks` lists the
verbs, and a task's `run` line can be copied into a terminal. mise itself is a dependency of exo's
machines only. On Home, exo uses its pinned release under its tools folder, or a `mise` already on
PATH, or downloads the pinned release and checks its checksum on first use. The sandbox image
installs the same release. Repos carry only the text file.

## Standard commands

Standard commands are the ones exo runs itself. Each has a contract the task must meet and a stub
that new projects start with. There is one so far:

- `preview` serves the project's web interface on `$HOST:$PORT`, which exo sets. See
  [preview servers](preview.md) for how exo runs, publishes and links it.

`exo new` writes a `mise.toml` with the standard stubs and commits it with the README, so the web
interface is part of a project from its first commit. The stub exits with a message until the
line is replaced. Imported repos are not written to; the check below says what they lack, and an
agent can add it in a chat.

## The commands check

The `commands` check is advisory: it always passes, and its output names the standard tasks the
project's config lacks, with the stub to add, and any `PORT` or `HOST` key in an env table, which
would override the values exo passes when it runs a task. It appears on the project page like the
other checks and can be turned off there. The check policy agents receive states the task contract.

## How exo runs a task

exo starts `exo command <name>` in the chat's sandbox, in the project folder, through its own
binary there. That supervisor runs `mise run <name>` in its own process group and ends the group
when its stdin closes, which is how the exo outside stops it: killing a `podman exec` client would
leave the process inside running. It trusts the folder and its parents up to the worktree root,
since the chat already runs that code, and answers mise's prompts with yes. Variables exo passes,
such as `PORT` and `HOST`, arrive in the process environment; a project's `[env]` table would win
over them, which is what the check warns about.

exo reads a project's tasks without a process: the `[tasks]` table of each mise config in the
project folder and the repo root, and executables in `mise-tasks`, `.mise-tasks`, `.mise/tasks`
and `.config/mise/tasks`. mise merges the root's config under the folder's at run time the same way,
and runs a task from the folder of the config that defines it.

## Adding a standard command

Add an entry to `standardCommands` in `internal/app/commands.go`: name, stub, contract and what exo
does with it. The scaffold, the check, the policy text and the agent's guidance follow from it.
Then give the feature that runs it a `startCommand` call, as the preview server does.
