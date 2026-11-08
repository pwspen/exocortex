# src
Agent Markdown image destinations use the chat image API; local files are captured by the server. Task events refresh only tasks; history retains rows and depth, accepting only its newest refresh. Sidebar handles, move buttons and arrow keys reorder projects globally; overview and number shortcuts follow.
Archived projects stay out of sidebar, number shortcuts and active Overview groups; Overview offers reactivation.
One file per view, with a sibling stylesheet:
| file           | what                                                                            |
| -------------- | ------------------------------------------------------------------------------- |
| `main.tsx`     | routes, sidebar and its usage meter, overview, and `App`                        |
| `util.tsx`     | route parsing, the toast, formatting helpers, shared `Gauge` and `ChatRow`      |
| `chat.tsx`     | a chat pane: messages, asks, diff                                               |
| `composer.tsx` | the message box, its drafts and attachments                                     |
| `effort.tsx`   | shared model-aware effort slider; levels come from the adapter, never guessed   |
| `project.tsx`  | project page, checks, charts, expandable recent commits sidebar, session import |
| `add.tsx`      | adding a project and its import report                                          |
| `settings.tsx` | the settings page and its sections                                              |
| `fields.tsx`   | `FieldsSection`, a settings form drawn from the server's field descriptors      |
| `flows.tsx`    | settings pages of the model flows: providers, keys, and side-by-side Try it     |
| `usage.tsx`    | the usage page                                                                  |
| `search.tsx`   | keyword search over ended chats; results link to the matching message           |
| `tray.tsx`     | the context tray                                                                |
| `tasks.tsx`    | idea capture, task priority/dependencies, readiness and scheduler status        |
| `stt.ts`       | dictation: mic, voice detection, the `Engine` of the chosen speech provider     |
| `hotkey.ts`    | browser-local dictation shortcut storage, recording, matching and labels        |
| `parakeet.ts`  | the in-browser Parakeet engine, loaded with `import()` as its own chunk         |
| `api.ts`       | API types and fetch helpers                                                     |
| `base.css`     | color tokens, resets, and classes shared across views (`.row`, `.btn`, …)       |
| `<view>.css`   | that view's styles, imported at the top of `<view>.tsx`                         |
Quota windows carry agent IDs; show separate limits, unknown prices, recovery notices and consistent
durations (5h, 7d). Below the API bar, show its next rolling-window expiry when counted usage exists.
Styles go beside their `.tsx`; shared classes belong in `base.css`. Nest view selectors under their own
class (`.runbar .doing`, not `.doing`). esbuild bundles imported files into `dist/app.css` in import order, base first.
Put derived state, like what the run bar shows or whether a draft can send, in an exported pure
function (`runState`, `canSend`) and test that function directly in `test.mjs`. Tests that render a
component pass hook state through the named helpers there (`composerState`, …), which own the hook order.
If you add or reorder a `useState` call, update its helper.
Keep colors as the tokens at the top of `base.css` so dark mode keeps working. A flat settings section is
descriptors in `settings.go` (see `fields/`) and a `FieldsSection` entry in `settingsSections`, not
a new component. Only a section that needs its own interaction gets a component and endpoint.
Ideating chats omit `mode` from JSON. Chat controls request 1–3 plans or authorize the best idea. Plans progress from focused fixes to broader structural improvements. Do now starts approved work; Save for later queues the same chat without starting a turn. Approval scope remains visible in chat metadata. Auto selects an agent once at chat creation; hide effort overrides until a specific agent is selected.
Effort changes apply between turns and must not interrupt a running agent. The slider shows the adapter-reported default or Unknown; only actual levels occupy steps.
There is no send button: Enter sends. While a turn is live, a pulsing run bar above the reply box
shows what the agent is doing, with the turn's run time at its top right.
Each of the person's messages opens a turn: a rule with "You · time" above a right-aligned bubble with
an accent rail, and the agent's reply starts with an "Agent" label.
Messages follow new output only while scrolled to the bottom. Scrolled up, the pane holds the messages
already on screen, so streaming never moves or re-renders them, and a New output pill brings it back.
The messages get the pane's full height. A chat's title, facts, actions, notices and commits live in a
side column on the right, and a pane under 760px folds that column into a strip across the top. Keep
the actions there in the Changes view too, so the Chat button stays in the same place. The usage
gauges live at the foot of the sidebar, not in a bar across the top. An open proposal gets its own
scrolling column right of the messages at any width, never the footer.
Dictation shortcuts are opt-in and saved per browser in Settings → Models → Dictation. The shortcut targets the
focused or last-focused composer (first visible composer if neither exists). Its second press waits for
all transcription before sending; failed transcription keeps the draft. Clicking the mic only stops,
without sending. Navigation or unmounting must never submit a dictation draft.
Chat actions use Option+M (merge), Option+W (close), Option+R (reopen), and Option+D
(Chat / Changes), including while typing. Target the focused or last-focused pane; ignore repeats.
Picking a proposal focuses its reply box; Enter on an option submits, Space toggles.
Commit lists share square-root-scaled green/red edit bars (64px at 1,000, capped with 1k+ above that) in util.tsx; exact counts use instant styled tooltips and accessible labels. Project chart and commit rows share hover by SHA. Its x-axis toggle saves per project; LOC, lanes and hover share commit or elapsed-time spacing.
