# Project checks and requirements

The project page's Checks switch, beside the restart controls, shows a one-row checks strip above
the chat composer. The switch is remembered per project in the browser and changes no policy.
Each check saves independently and starts enabled: formatting, linting, types, supported files,
folder READMEs, README length and dependency age. Unchecked checks dim without changing the strip's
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

Existing and new projects use the same policy: enabled checks block commits and merges on failure
and feed the bounded automatic fix flow after turns. Disable individual checks to relax requirements
for an existing repo. Run checks validates the base branch. The strip shows Passed, Failed or
Not run; a failure offers Fix these, and clicking Failed opens its output below the strip.

Every agent turn receives the current policy so resumed chats learn about changes without replacing
their cached briefing. Exo stops requesting disabled requirements; repository-authored instructions
remain applicable. Reading README context remains available even when README checks are disabled.
