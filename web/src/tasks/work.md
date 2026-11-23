# Work

Work items have a title, a self-contained abstract, a project, an origin and usually a source chat.
Agents use `queue` to capture goals displaced by prerequisites or explicitly deferred by the person.
The request is persisted immediately; the agent can continue within its existing approved scope.
Only the person can approve, edit, dismiss or mark work done. Capturing work never authorizes it.
GitHub sync also files a request, with no source chat, when a base has diverged from GitHub, and
dismisses it if the bases match again before anyone starts it.

## Origin

`human` (a plan approved with Save for later or Do now), `chat` (an agent's `queue` call), `sync`
(GitHub reconcile) or `guide` (a project guide's `queue` call). Items saved before
origin was recorded have it inferred from their first approval. Every origin enters through the
same states; no origin can approve or start work.

## States and lanes

Stored states: `pending` → (Approve) `queued` → (Start) `active` → (execution chat merges) `done`.
Edit returns `pending` or `queued` to `pending` and revokes approval. Dismiss and Already done close
unstarted or stalled work. Do now saves work as `active` in the approving chat.

The server derives one lane per item on every read, so chats closing or merging move work without
writes:

| lane      | when                                                                         | actions                                               |
| --------- | ---------------------------------------------------------------------------- | ----------------------------------------------------- |
| Decide    | `pending`                                                                    | Approve, Edit, Already done, Dismiss                  |
| Ready     | `queued`                                                                     | Start, Edit, Already done, Dismiss                    |
| Starting  | `active`, launch in progress                                                 | none                                                  |
| In flight | `active`, execution chat open                                                | continue in that chat                                 |
| Stalled   | `active`, execution chat closed unmerged, missing, or moved to another scope | Retry preparation (if missing), Already done, Dismiss |
| Stale     | unstarted, source chat ended, untouched for 14 days                          | as Decide or Ready                                    |
| Closed    | `done` or `dismissed`                                                        | none                                                  |

Stale is not a stored state: the item keeps its approval and leaves the lane if it is edited or its
source chat reopens. Already done records that another chat covered the work; nothing runs.

## Views

Each project’s Overview lists its work as one-line rows beside chats (see
[navigation](../app/navigation.md)): Decide, Starting, Stalled, Ready and Stale rows, in that order, in the
Queued box. In-flight work isn't listed, since its execution chat's tile already is; Closed work
isn't listed at all. Starting work from a project’s Overview picks its new chat there instead of opening it. Clicking a title expands the abstract. Approve, Start or Retry is the
row's filled button, or Open chat for stalled work that can't be retried; Edit, Already done and
Dismiss sit in its ⋯ menu, and Edit opens the form in place.
Source chats show their own unstarted and starting items as the same rows.
Work events refresh these views without invalidating project data; reconnect reloads their state.

## Execution

Do now approves the displayed plan and note and starts in the current chat. Save for later
approves without parking that conversation; if quota prevents Do now, it also saves approved work
for a manual start. Start creates one fresh chat from the current base, with the exact approval and
source link. The execution chat receives the abstract, attached context and approved images.
It uses the Worker role's model slots from Settings → Models → Agents.
An interrupted start retains its reserved chat identity; retries reuse its branch and worktree and
never create another execution. Closed chats are not marked done; merging the execution scope is.
If a chat approves a different scope, the original work stalls for review rather than completing.

Work is stored in the private history SQLite database. Starting work always requires a manual action.
