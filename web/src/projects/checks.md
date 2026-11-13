# Project checks and requirements

The project page puts checks and requirements above the chat composer. Each check saves
independently and starts enabled: formatting, linting, types, supported files, folder READMEs,
README length and dependency age. A disabled check runs no commands and appears as skipped,
including in CLI output. Folder README presence and README length are independent requirements.

Policies live in exo's project settings, not the repository or a chat branch. They apply to existing
and new chats, manual checks, commit hooks and merge validation, including the merge's formatting
pass. Container project settings are refreshed when a policy changes. Different registered
projects within a monorepo can have different policies. Changing a policy clears the project's
previous check result; the next run reports the new policy.

On first use after a backend restart, existing containers refresh their shared exo binary before
running agents, hooks or checks, so they use the updated checker without needing a new chat.

The README line limit accepts 1–10,000 lines. Blank inherits `readme_max_lines` from `exo.json`
(default 60). Disabling the length check preserves the chosen limit for re-enabling it.
Existing `exempt` paths and `allow_deps` exceptions in `exo.json` still apply.

Existing and new projects use the same policy: enabled checks block commits and merges on failure
and feed the bounded automatic fix flow after turns. Disable individual checks to relax requirements
for an existing repo. Run checks validates the base branch. Failed results expand automatically and
offer Fix these; successful results can be expanded.

Every agent turn receives the current policy so resumed chats learn about changes without replacing
their cached briefing. Exo stops requesting disabled requirements; repository-authored instructions
remain applicable. Reading README context remains available even when README checks are disabled.
