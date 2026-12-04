# Private history

`$EXO_HOME/history/history.sqlite` is the authoritative store for chats, messages, usage and approvals.
The history package owns SQLite, schema versions, filtering and FTS5. App owns redaction, live caches,
agent sessions and presentation. JSON snapshots retain provider-specific fields; generated
SQL columns expose query fields without duplicate values to synchronize. Tools and approvals are
SQL views over their owning records. Saves replace a chat and its search documents atomically.
The `tool_calls` ledger records observed tool calls, review requests, decisions and reported
outcomes. Its rows outlive their chat. Each review stage's safety score, threshold and assessment
is kept in `tool_call_reviews`, one row per stage, independently of the final authorization. Native calls observed during execution have no exo decision.
On restart, live reviews expire and unfinished executions record an interruption. Undecided
gateway reviews saved with an open chat can still be answered.
Usage reports and rolling budget totals aggregate the ledger in SQL. Historical turns are not
loaded into Go caches; only uncommitted usage is retained for retry until its chat transaction succeeds.
Turn completion publishes immediately and saves pending usage in the background completion worker.
Agent event callbacks must never wait for persistence: capturing raw sessions may call back into
the same adapter's protocol reader, which cannot answer until its event callback returns.
Open chats keep messages in memory for streaming and agent resume. Ended chats keep metadata only;
reading and handoff query stored messages without retaining transcript caches.
Successful close/merge cleanup releases messages; failed persistence keeps them for recovery.
Metadata-only saves preserve message rows, usage and body search documents.
Work items and their scope approvals live in `work_items`; app owns human approval, manual starts and opt-in dispatch.

## Event ledger

Every countable thing takes one shape: time, project, kind, value, and the ref and chat that
produced it. The `events` table holds what nothing else records, written as it happens from
`metrics.go`: each commit that lands (`commit.landed`, valued by lines changed, ref the SHA), each
merge (`merge`, ref the new base SHA, data the tree hash the LOC cache is keyed by), and each
check run before a merge or after a turn (`check.merge`, `check.turn`, value 1 passed or 0 failed).
A kind and ref pair is recorded once, so retried merges don't double count. Kinds are named in
`events.go`; add one there before writing it, and chart it or don't add it.

Token usage and the person's corrections stay in the tables that own them. The `friction_events`
view derives corrections from `tool_calls`, `work_items` and `chats`, and the `metrics` view presents
events, usage (`tokens`, input plus output plus cache writes) and corrections (`friction.denied`,
`friction.dismissed`, `friction.unmerged`) in the ledger's shape. `Series` reads the view per UTC
day for one project or all, with exact kinds or a family like `friction.`; `GET /api/metrics` exposes
it with `project`, `kinds`, `from` and `to`. Lines of code are a property of a tree, not an event,
and stay in the LOC cache; a merge event's tree hash joins the two. Commits per day on the History
page still come from git, which also sees commits that didn't land through exo.
Settings and credentials retain their own storage.

The history directory is owner-only. Images and raw resume files live under `history/assets/<chat>/`;
these files are never mounted into agent containers. Adapters receive their own resume data through
Host. Structured data is redacted before storage. Images cannot be scanned for secrets.

## Recovery

SQLite schema setup creates missing database objects and preserves saved chat and message rows.
A chat parked by the retired scheduler loads as closed and its active approval is revoked.
Old task queue JSON and flow usage files are archival. Chat transcripts stored only in Git can be
read in the old logs worktree or with `git show exo/logs:<project>/<chat>/messages.jsonl`. Use a
previous exo release to import those into the app before upgrading. Existing recovery bundles
and copied transcripts can also be read directly.

`exo backup <dir>` writes a complete backup into a new timestamped folder under `dir` while exo
runs: the state files (config, projects, secrets, token, voice, quota, RunPod), the history copied
through `VACUUM INTO` so no WAL transaction is missed, its assets, and one git bundle per repo
holding the base and every `exo/chat/*` branch, with origin recorded. Caches, installed tools and
agents' native sessions are left out. `exo restore <folder> [--repos <dir>]` unpacks one into an
empty home: repos go under `--repos` or back to their recorded paths, a repo already present is
kept, and project repo paths, chat worktrees and scan folders follow the repos that moved.
Restore refuses while a Home is reachable and is intended for recovery into a fresh installation.
For a planned transfer use [Make Home](../../docs/machines.md#moving-home), which sets the new
`public_host` and retires the old Home. Host sign-ins for `gh`, `claude` and `codex` are per machine.

## Search and reading

User search and the agent `search` tool share SQL filters and the FTS5 query path. Search also
accepts opaque references and full commit hashes; abbreviated hashes require a project filter. Default results
are ended chats. Explicit status filters can find open chats' saved content. Search indexes titles,
human messages and assistant replies, excluding automatic messages and tool payloads. Existing
plural folding, last-word prefixes, title boosts and one best snippet per chat are retained.

`GET /api/history` and the agent `read_chat` tool accept `ref` or `commit` plus `project`.
References can be internal chat IDs or opaque public references. Offset pagination defaults to
50 messages, caps at 100 and returns `next` when more exist. These endpoints require normal
authentication; a public reference grants no access. Negative offsets are rejected.

## Commit links and export

Each chat gets a random 128-bit public reference stored in SQLite. A prepare-commit-msg hook adds
`Exo-Chat: <reference>` before signing. It keeps existing references when commits are replayed.
The worktree's Git admin directory stores only the reference, allowing container hooks to add it
without database access. Reused containers refresh the exo-owned hook at startup.
Exo installs repository hooks without replacing another author's hooks or
changing a shared core.hooksPath directory. Custom hook setups must chain `exo commit-message`.

Trailers survive normal rebases and exo's fast-forward merge. External tools that replace commit
messages, including squash merges, must preserve trailers themselves. Public references expose
exo usage and grouping, never transcript contents or internal chat IDs. They are not signatures.
Project history resolves trailers locally and falls back to recorded SHAs for older commits.

Markdown and JSONL exports contain saved conversation text only. They omit tool payloads, attached
images, context and raw sessions; Markdown image destinations become omission markers. Exports
are explicit downloads for review and sharing. Exo never pushes them or the private database.
