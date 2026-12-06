# Work

Work items have a title, a self-contained abstract, a project, an origin and usually a source chat.
Agents use `queue` to capture goals displaced by prerequisites or explicitly deferred by the person.
The request is persisted immediately; the agent can continue within its existing approved scope.
Only the person can edit, dismiss or mark work done. The person approves work, or a project guide
does under the policy the person sets (see [Guide approval](#guide-approval)). Capturing work never
authorizes it.
GitHub sync also files a request, with no source chat, when a base has diverged from GitHub, and
dismisses it if the bases match again before anyone starts it.

## Origin

`human` (a plan approved with Save for later or Do now), `chat` (an agent's `queue` call), `sync`
(GitHub reconcile) or `guide` (a project guide's `queue` call). Items saved before
origin was recorded have it inferred from their first approval. Every origin enters through the
same states; filing work never approves or starts it, whoever files it. Origin records who filed
the item; its approval records who approved it.

## States and lanes

Stored states: `pending` → (Approve) `queued` → (Start) `active` → (execution chat merges) `done`.
Edit returns `pending` or `queued` to `pending` and revokes approval. Dismiss closes unstarted or
stalled work, whether it's unwanted or another chat already covered it; `done` is left to merges. Do now saves work as `active` in the approving chat.

The server derives one lane per item on every read, so chats closing or merging move work without
writes:

| lane      | when                                                                         | actions                                 |
| --------- | ---------------------------------------------------------------------------- | --------------------------------------- |
| Decide    | `pending`                                                                    | Approve, Edit, Dismiss                  |
| Ready     | `queued`                                                                     | Start, Edit, Dismiss                    |
| Starting  | `active`, launch in progress                                                 | none                                    |
| In flight | `active`, execution chat open                                                | continue in that chat                   |
| Stalled   | `active`, execution chat closed unmerged, missing, or moved to another scope | Retry preparation (if missing), Dismiss |
| Stale     | unstarted, source chat ended, untouched for 14 days                          | as Decide or Ready                      |
| Closed    | `done` or `dismissed`                                                        | none                                    |

Stale is not a stored state: the item keeps its approval and leaves the lane if it is edited or its
source chat reopens.

## Guide approval

A project guide can approve a `pending` item of its own project with the `approve` gateway tool,
offered to guide chats only. It always carries a note, appended under "Note from the guide when
approving", so the worker gets the conversation's context as approved scope. The approval records
`source` `guide` and `by` the guide chat; the person's keep `source` `queue` and no `by`. Rows and
the expanded item read "approved by guide". Otherwise it is an ordinary approval: the item enters
Ready and starts the same way.

The tool's policy, under Guide tools in Settings → Models → Agents, decides how a call runs.
Approved in exo, the default, holds it as a card through [request review](../../../internal/app/review.md),
with the person as the final stage; the card shows the title, note and abstract. Runs without
asking is a standing authorization that applies at once. Hidden turns it off. The hold pins the
item's `updated`, so approving a card for an item edited since then is refused.

## Views

Each project’s Overview lists its work as one-line rows beside chats (see
[navigation](../app/navigation.md)): Decide, Starting, Stalled, Ready and Stale rows, in that order, in the
Queued box. In-flight work isn't listed, since its execution chat's row already is; Closed work
isn't listed at all. On Overview the rows are brief: clicking a title selects the row, clearing any
selected chat, and the task fills the pane under Running with its abstract and the chats it names,
each picked in place. The bottom composer takes the task: its buttons are the row's actions, with
Approve, Start or Retry first and Edit and Dismiss after, never in a menu. Its placeholder names
the primary action and task, and Enter sends it with the typed note, or without one when empty.
Edit opens the form in the pane. Clicking the title again, picking a chat or ⌥N clears the
selection. Starting work from the Overview picks its new chat there instead of opening it.
The note is appended to the abstract under "Note from the person when approving" (a guide's has
its own heading), so it joins the approved scope the execution chat receives. A note with Start
re-approves the extended abstract in the same step.
In a source chat's side panel the same rows carry their own actions: the title expands the
abstract, Approve, Start or Retry is the filled button, or Open chat for stalled work that can't be
retried, and Edit opens the form in place.
Each row starts with the model it will start or runs on, as an icon only (see the roster icons in the
[guide](../../../docs/guide.md)): a dashed ring for the Worker role's default, a roster slot's
icon when pinned, or the execution chat's slot once started. On Decide, Ready and Stale work,
clicking it, in the pane on Overview or on the row elsewhere, cycles Default and then each slot. Started rows cycle the slots alone, except while
starting or mid-turn; a closed execution reopens on the new slot.
Source chats show their own unstarted and starting items as the same rows.
Work events refresh these views without invalidating project data; reconnect reloads their state.

## Execution

Do now approves the displayed plan and note and starts in the current chat. Save for later
approves without parking that conversation; if quota prevents Do now, it also saves approved work
for a later start. Start creates one fresh chat from the current base, with the exact approval and
source link. The execution chat receives the abstract, attached context and approved images.
It uses its pinned slot, or else the Worker role's model slots from Settings → Models → Agents.
Pinning a slot keeps approval, since the model isn't part of the scope. A pin to a removed slot
falls back to the Worker role. Changing started work's model switches its chat: the same harness
resumes its session on the new model, while another harness starts a new session and its next turn
re-reads the conversation as text, a new cache write without earlier tool output. Quota fallback
moves chats the same way.
An interrupted start retains its reserved chat identity; retries reuse its branch and worktree and
never create another execution. Closed chats are not marked done; merging the execution scope is.
If a chat approves a different scope, the original work stalls for review rather than completing.

Work is stored in the private history SQLite database. Projects can also start approved Ready work through **Automatic dispatch** on Overview.

## Automatic dispatch

A positive daily share opts the project into background work on that subscription harness.
Shares across projects sum to at most 100% per harness. Exo reserves 10% of each active
quota window for interactive work and divides remaining weekly capacity across days to reset.
Unused capacity carries forward in the remaining weekly balance. Each project's share of that
daily allowance covers every project chat and project-owned subscription call, including naming and
request reviews. Overview shows the estimate alongside measured Guide, Worker and other project tokens. Counters use UTC days.

The dispatcher checks every 15 seconds. It resumes quota-paused work before starting another
Ready item in the same project. Worker starts honor the configured role slots; pinned work only starts on its slot's harness,
so it waits for that harness's share while other harnesses take unpinned work. The project queue target defaults to one.
Ready and Decide count toward it. Starting a task opens a slot. An established guide proposes
the shortfall in batches of up to three. Zero turns off replenishment. After a dismissal or an
empty batch the guide waits for a human guide message or the next UTC day. Recent approved and
dismissed scopes are included in its briefing. Workers take
precedence across projects on the same harness. Every proposal goes through the usual approval,
by the person or, under its policy, by the guide that proposed it.

Starts stop at 95% of the daily target. A running job can finish within two minutes of reaching
the gate or until observed usage reaches 105% of target. Rejection interrupts the job. A worker
keeps its session, worktree, images and approval for the next eligible dispatch. A human stop or
an unrelated agent failure leaves continuation to the person.

Quota snapshots cover the whole account, including outside activity. Exo estimates a project's use
from weekly movement observed on project activity within the same reset window. It waits for current
weekly and short-window readings, including after a reset. Codex can refresh while idle. Claude
needs a reading from a chat when its last snapshot is older than 30 minutes. API logins cannot run
subscription jobs. Paid review calls use the separate rolling API budget.
