# Private history

`$EXO_HOME/history/history.sqlite` is the authoritative store for chats, messages, usage and approvals.
The history package owns SQLite, schema versions, filtering and FTS5. App owns redaction, live caches,
agent sessions, migration and presentation. JSON snapshots retain provider-specific fields; generated
SQL columns expose query fields without duplicate values to synchronize. Tools and approvals are
SQL views over their owning records. Saves replace a chat and its search documents atomically.
Held gateway calls are an append-and-update log in `held_calls`, whose rows outlive their chat.
Usage reports and rolling budget totals aggregate the ledger in SQL. Historical turns are not
loaded into Go caches; only uncommitted usage is retained for retry until its chat transaction succeeds.
Turn completion publishes immediately and saves pending usage in the background completion worker.
Agent event callbacks must never wait for persistence: capturing raw sessions may call back into
the same adapter's protocol reader, which cannot answer until its event callback returns.
Schema upgrades repair old token counters and preserve attribution before an adapter changes.
Open chats keep messages in memory for streaming and agent resume. Ended chats keep metadata only;
reading and handoff query stored messages without retaining transcript caches.
Successful close/merge cleanup releases messages; failed persistence keeps them for recovery.
Metadata-only saves preserve message rows, usage and body search documents.
Work items and their scope approvals live in `work_items`; app owns human approval and manual execution.
Legacy queue JSON and follow-up suggestions import once in a transaction, retaining approvals and links.
Settings and credentials retain their own storage.

The history directory is owner-only. Images and raw resume files live under `history/assets/<chat>/`;
these files are never mounted into agent containers. Adapters receive their own resume data through
Host. Structured data is redacted before storage. Images cannot be scanned for secrets.

## Migration and recovery

Server startup migrates each repository once its projects are registered. New repositories never
get a logs branch. Migration retains a verified Git bundle and byte-verified working files under
`history/recovery/<repository-key>/migration-*/`. This includes uncommitted attachments and all old
committed revisions. Recovery copies are never an active data source. Legacy flow files are read only until their
import marker is committed; subsequent starts use SQLite even if those old files change.

Import preserves metadata, message ordering, usage attribution, approvals and resume artifacts.
Records are read back and compared before removal. Failures leave the old source intact; retry skips
already imported chats. A changed branch or conflicting asset stops migration. The old worktree and
branch are removed only after verification. No remote is changed, and previously published history
is not removed from remote repositories. Existing source commits are never rewritten for migration.

For a complete backup, stop exo and copy the history directory, including assets. While running, use
SQLite's backup API or `.backup` command for the database; copying only the database file can omit
WAL transactions. Keep resume artifacts and attachments with the backup.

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
