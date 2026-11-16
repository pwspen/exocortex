# Work queue

Work items have a title, a self-contained abstract, a project and a source chat.
Agents use `queue` to capture goals displaced by prerequisites or explicitly deferred by the person.
The request is persisted immediately; the agent can continue within its existing approved scope.
Only the person can approve, edit or dismiss a request. Capturing work never authorizes it.
GitHub sync also files a request, with no source chat, when a base has diverged from GitHub, and
dismisses it if the bases match again before anyone starts it.

Plans and future work share the same approval record. Do now approves the displayed plan and note
and starts in the current chat. Save for later approves without parking that conversation; if quota
prevents Do now, it also saves approved work for a manual start. Start creates one fresh chat from
the current base, with the exact approval and source link. It requires no second plan approval.
The execution chat receives the abstract, attached context and approved images.

Editing a queued item's title or abstract revokes its approval and returns it to pending.
Stale decisions from another pane are rejected. Once started, work is continued in its execution
chat rather than starting another copy or editing its approved scope in the queue.
An interrupted start retains its reserved chat identity. Open that chat to continue, or explicitly retry preparation if it is missing; retries reuse
its reserved branch and worktree. Startup
and retries never silently create another execution. Closed chats are not marked done; merging the execution scope is. If a chat approves a different
scope, the original work remains visible for review rather than being marked done with the new scope.

The table filters by project and hides merged and dismissed work by default. Dismiss all, after a
confirmation, dismisses each shown item that has no execution chat yet. Source chats show
outstanding requests and queued items. Overview shows pending requests and resurfaces queued work
when its source conversation finishes, closes or merges. A reminder doesn't claim a blocker is fixed.
Work events refresh these views without invalidating project data; reconnect reloads their state.

Work is stored in the private history SQLite database. A one-time transactional import retains
old queue approvals and existing execution links, releases parked source chats, and keeps old
follow-up suggestions as unapproved requests, with any opened discussions still linked. The legacy JSON file remains as recovery data.
There is no automatic dispatch, queue auto-merge, concurrency target or dependency scheduler.
