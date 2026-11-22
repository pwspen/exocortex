# Project checks and requirements

The project page's Checks switch, beside the restart controls, shows a one-row checks strip above
the chat composer. The switch is remembered per project in the browser and changes no policy.
Each check saves independently and starts enabled: formatting, linting, types, supported files,
folder READMEs, README length, dependency age and commit size. Unchecked checks dim without changing the strip's
height. A disabled check runs no commands and appears as skipped in results, including CLI output.
Folder README presence and README length are independent requirements.

Policies live in exo's project settings, not the repository or a chat branch. They apply to existing
and new chats, manual checks, commit hooks and merge validation, including the merge's formatting
pass. Container project settings are refreshed when a policy changes. Different registered
projects within a monorepo can have different policies. Changing a policy clears the project's
previous check result; the next run reports the new policy.

On first use after a backend restart, existing containers refresh their shared exo binary before
running agents, hooks or checks, so they use the updated checker without needing a new chat.

The project page does not edit the README line limit or base branch. A stored policy limit
(1–10,000 lines) still applies; otherwise `readme_max_lines` from `exo.json` (default 60) does.
Disabling the length check preserves the limit for re-enabling it.
Existing `exempt` paths and `allow_deps` exceptions in `exo.json` still apply.

Commit size limits the lines one commit adds, and separately deletes, to 10 to the power set in
**Settings → Limits** (1–6, default 4, so 10,000). It ignores binary files, lockfiles and
`exempt` paths. The commit hook checks the staged change. After turns and before merges exo checks
every commit since the base on this machine, since it only reads git, so commits that skipped the
hook still fail. Container homes get the limits beside their projects and are refreshed on save.

Existing and new projects use the same policy: enabled checks block commits and merges on failure
and feed the bounded automatic fix flow after turns. Disable individual checks to relax requirements
for an existing repo. Run checks validates the base branch. The strip shows Passed, Failed or
Not run; a failure offers Fix these, and clicking Failed opens its output below the strip.

Every agent turn receives the current policy so resumed chats learn about changes without replacing
their cached briefing. Exo stops requesting disabled requirements; repository-authored instructions
remain applicable. Reading README context remains available even when README checks are disabled.

## Languages and toolchains

Open **Settings → Languages & Toolchains** to edit the global catalog. It starts with Go,
Python, JavaScript/TypeScript and Rust. Each definition covers file extensions and has separate
commands for format-check, autoformat, lint and type-check. Commands are arrays containing an
executable name and its arguments. Leave a command empty to skip it. With only a format-check
command, exo checks formatting during the automatic check pass too.

Go and Rust keep using their module manifests. JavaScript/TypeScript finds Biome and TypeScript
configurations and offers a fallback command for projects without tsconfig.json. Python and new
languages run commands from the project root. An argument of `${files}` expands into matching paths
relative to the command's working directory. The defaults also use `${null}` for the system's null
device and `${cutoff}` for the dependency age cutoff. Exo resolves commands against module-local and
project-local Node binaries, the shared tools and PATH, in that order. Custom executables must be
installed in the environment running the check, including containers for contained chats.

New projects copy the saved global definitions on registration. Existing projects start with
the built-in definitions. Saving the global catalog only changes the defaults. **Apply to all
active projects** and **Update from global defaults** copy the saved definitions to active projects
or one project, respectively. The project page shows the adopted commands and has an **Enabled**
checkbox per language. Built-ins start checked and other languages start unchecked. The copy
preserves project choices by language ID, even if a definition is removed and later restored.

Disabled languages run no commands. With the Files check enabled, exo blocks edits and additions
for disabled languages and flags unsupported text. Untouched legacy files and deletions can stay.
The commit hook uses staged paths, and chat validation compares against the base so it sees work
already committed on the chat branch. The existing file exemptions apply to paths outside the
catalog, including common documentation, configuration, assets and build files, plus repo-specific
exceptions in exo.json.
