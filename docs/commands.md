# Project commands

A project's commands are tasks in its [mise](https://mise.jdx.dev) config, `mise.toml` in the
project folder or the repo root. One named verb is what you type at a shell, what the agent reads
in the repo, and what exo runs and supervises, so the three never drift. The same manifest can pin
the project's tools and env, which is why mise rather than a bare task runner: the file exo reads
for commands today is the one that can describe a per-project toolchain later.

A task is plain shell. Nobody who clones the repo needs mise to use it: `mise tasks` lists the
verbs, and a task's `run` line can be copied into a terminal. mise itself is a dependency of exo's
machines only. On Home, exo uses its pinned release under its tools folder, which `install.sh`
fetches and checks against its checksum, or a `mise` already on PATH, or downloads the release
itself on first use. The sandbox image installs the same release, and a test keeps the three pins
the same. Repos carry only the text file. exo's own repo is a project like any other: `mise run
build` installs the Go and Node its tools table pins and builds the UI and binaries, so
`install.sh` needs only git, curl and tar on the machine.

## Standard commands

Standard commands are the ones exo runs itself. Each has a contract the task must meet and a stub
that new projects start with. There is one so far:

- `preview` serves the project's web interface on `$HOST:$PORT`, which exo sets, plus any extra
  port variables the project's `exo.json` names under `ports`. See [preview servers](preview.md)
  for how exo runs, publishes and links it.

`exo new` writes a `mise.toml` with the standard stubs and commits it with the README, so the web
interface is part of a project from its first commit. The stub exits with a message until the
line is replaced. Imported repos are not written to; the check below says what they lack, and an
agent can add it in a chat.

## The tools table

The `[tools]` table of the same config declares which languages the project uses, by the mise tool
that provides them: `go`, `node` or `bun`, `python` or `uv`, `rust`, as the catalog's **Tools**
field says. The `tools` check types that table against the catalog the way the commands check
types the tasks. It is advisory, always passing, and reports languages the tree uses that no tool
declares, with the entry to add; tools no catalog language claims, which exo therefore never checks
or installs; versions that aren't an exact release, since the age rule needs a date; and exact
versions tagged under a week ago, read from the tool's GitHub tags through the same cache the
dependencies check uses. A disabled language is not asked for.

After a turn, when the project already has a mise config, exo writes the entries it can infer, at
the versions installed where the check runs, the way autoformat writes files; the step says what it
added. A project with no config gets the advice only.

The table is also what provides the tools. Before the checks and when a worktree installs its
dependencies, exo runs `mise install` for the exact, old enough entries the catalog knows and puts
their bin folders on the steps' PATH, after the repo's own `node_modules/.bin` and before the shared
JS tools. A pinned Go, Node, uv or Rust therefore appears on its own, on Home and in the sandbox,
where installs persist in the shared cache volume; "X is not installed" is left for tools the table
doesn't name, which the fix above adds. A version under a week old is not installed, as with any
dependency, and the tools check says why. An install that fails is a warning on the check result.

## Checks and fixes

The catalog separates what a language must provide from what it may. Checks are required: format
check, lint, types and tests, and a saved language missing one is refused. Fixes are optional:
autoformat and lint fix. After a turn exo runs each language's fixes, then its checks, so the agent
only sees what tooling couldn't settle. Autoformat replaces the format check, since a formatter
that exits clean has formatted; a lint fix runs unrecorded before the lint check, because ruff and
biome exit nonzero whenever anything remains, which says nothing about the fix itself. Go has no
lint fix and is not penalised; the project page says so. The check policy agents receive names
the fixes that run first.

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

A [project service](services.md) runs a task differently: on Home under systemd, from the merged
checkout, with the same `MISE_YES` and trusted paths but no supervisor, since systemd ends the
unit's control group itself.

exo reads a project's tasks without a process: the `[tasks]` table of each mise config in the
project folder and the repo root, and executables in `mise-tasks`, `.mise-tasks`, `.mise/tasks`
and `.config/mise/tasks`. mise merges the root's config under the folder's at run time the same way,
and runs a task from the folder of the config that defines it.

## Adding a standard command

Add an entry to `standardCommands` in `internal/app/commands.go`: name, stub, contract and what exo
does with it. The scaffold, the check, the policy text and the agent's guidance follow from it.
Then give the feature that runs it a `startCommand` call, as the preview server does.
