# Project checks and requirements

The project’s **Settings** tab shows the checks strip with the other project controls.
Each check saves independently and starts enabled: formatting, linting, types, tests, supported files,
folder READMEs, README length, dependency age, commit size, commit messages, commit author and secrets. Unchecked checks dim without changing the strip's
height. A disabled check runs no commands and appears as skipped in results, including CLI output.
Folder README presence and README length are independent requirements. Tests run where a language
has test files; a passing run's coverage is kept by tree for the History tab and never blocks anything.

Policies live in exo's project settings, not the repository or a chat branch. They apply to existing
and new chats, manual checks, commit hooks and merge validation, including the merge's formatting
pass. Container project settings are refreshed when a policy changes. Different registered
projects within a monorepo can have different policies. Changing a policy clears the project's
previous check result; the next run reports the new policy.

On first use after a backend restart, existing containers refresh their shared exo binary before
running agents, hooks or checks, so they use the updated checker without needing a new chat.

The README line limit and base branch are configured outside this tab. A stored policy limit
(1–10,000 lines) still applies; otherwise `readme_max_lines` from `exo.json` (default 60) does.
Disabling the length check preserves the limit for re-enabling it.
Existing `exempt` paths and `allow_deps` exceptions in `exo.json` still apply.

Commit size limits the lines one commit adds, and separately deletes, to 10 to the power set in
**Settings → Limits** (1–6, default 3, so 1,000). It ignores binary files, lockfiles and
`exempt` paths. The commit hook checks the staged change. After turns and before merges exo checks
every commit since the base on this machine, since it only reads git, so commits that skipped the
hook still fail. Container homes get the limits beside their projects and are refreshed on save.

## Commit messages and author

The **Commits** section on the Settings tab holds the rules: the longest title (default 72
characters), an optional regular expression every title must match, the changed-line count above
which a commit needs a description, and the most description lines. Comment lines and a closing
block of trailers, such as `Exo-Chat` and `Co-Authored-By`, don't count. Merge commits skip the
message rules. The `commit-msg` hook checks a message against the projects it stages files in, or
every project in the repo when it stages nothing; after turns and before merges exo checks every
commit since the base, like commit size. Commits already on `origin/<base>`, such as ones a
reconcile merge brings in, are skipped.

An author name or email, empty by default, sets who commits. Agents get it as `GIT_AUTHOR_*` and
`GIT_COMMITTER_*`, on this machine and in containers. exo's own commits use it: leftover edits
before a merge, merge commits, the plot amend and the committer of rebased commits. Without it,
agents use git's configuration and exo commits as `exo <exo@localhost>`. With it set, the Author
check rejects commits authored or committed by anyone else, and its failure says how to recommit
them. Both checks and the rules appear in each chat's check-policy briefing.

## Secrets

The Secrets check blocks commits that add a recognisable key (API keys, GitHub, GitLab, AWS,
Google, Slack, Stripe and npm tokens, private keys, JWTs) or a literal value of exo's service
secrets or this machine's secret-named environment variables. Unlike log redaction it ignores
name-based guesses such as `password = …`, and the repo's `.env` files, whose examples are meant to
be committed. The commit hook checks the staged lines, in containers with patterns only, since they
hold no secrets. After turns and before merges exo checks the added lines and message of every
commit since the base, so a key added and later deleted still fails. Failures name the commit,
file and kind of key, never the value. Paths in the project's `exempt` list are skipped, for test fixtures.

Existing and new projects use the same policy: enabled checks block commits and merges on failure
and feed the bounded automatic fix flow after turns. Disable individual checks to relax requirements
for an existing repo. Run checks validates the base branch. The strip shows Passed, Failed or
Not run; a failure offers Fix these, and clicking Failed opens its output below the strip.

Each chat gets the effective check policy in its initial briefing. When the policy text changes,
exo includes the update in the next turn, including after a resume. Exo stops requesting disabled requirements; repository-authored instructions
remain applicable. Reading README context remains available even when README checks are disabled.

## Languages and toolchains

Open **Settings → Languages & Toolchains** to edit the global catalog. It starts with Go,
Python, JavaScript/TypeScript and Rust. Each definition covers file extensions, the mise tool names
that declare the language in a project's `mise.toml`, and two groups of commands. Checks are
required: format check, lint, types and tests, and a saved language missing one is refused with the
reason. Fixes are optional: autoformat and lint fix. After a turn exo runs the fixes a language has,
then its checks, so the agent only sees what tooling couldn't settle; a lint fix's exit status is
ignored and the lint check that follows reports. Before a merge only autoformat runs. Commands are
arrays containing an executable name and its arguments. A language without a fix shows that on the
project page and is not penalised. See [project commands](../../../docs/commands.md) for the tools
check that types the `[tools]` table against this catalog.

Go and Rust keep using their module manifests. JavaScript/TypeScript finds Biome and TypeScript
configurations and offers a fallback command for projects without tsconfig.json. Python and new
languages run commands from the project root. An argument of `${files}` expands into matching paths
relative to the command's working directory. The defaults also use `${null}` for the system's null
device and `${cutoff}` for the dependency age cutoff. Exo resolves commands against module-local and
project-local Node binaries, the tools the project's `mise.toml` tools table pins, which exo
installs first, the shared tools and PATH, in that order. Custom executables outside that table must
be installed in the environment running the check, including containers for contained chats.

New projects copy the saved global definitions on registration. Existing projects start with
the built-in definitions. Saving the global catalog only changes the defaults. **Apply to all
active projects** and **Update from global defaults** copy the saved definitions to active projects
or one project, respectively. The project’s **Settings** tab shows the adopted commands and has an **Enabled**
checkbox per language. Built-ins start checked and other languages start unchecked. The copy
preserves project choices by language ID, even if a definition is removed and later restored.

Disabled languages run no commands. With the Files check enabled, exo blocks edits and additions
for disabled languages and flags unsupported text. Untouched legacy files and deletions can stay.
The commit hook uses staged paths, and chat validation compares against the base so it sees work
already committed on the chat branch. The existing file exemptions apply to paths outside the
catalog, including common documentation, configuration, assets and build files, plus repo-specific
exceptions in exo.json.
