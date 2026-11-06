# src

One file per view, so an agent only reads the part it changes:

| file           | what                                                                          |
| -------------- | ----------------------------------------------------------------------------- |
| `main.tsx`     | routes, sidebar, top bar, overview, and `App`                                 |
| `util.tsx`     | route parsing, the toast, formatting helpers, shared `Gauge` and `ChatRow`    |
| `chat.tsx`     | a chat pane: messages, asks, diff                                             |
| `composer.tsx` | the message box, its drafts and attachments                                   |
| `effort.tsx`   | shared model-aware effort slider; levels come from the adapter, never guessed |
| `project.tsx`  | a project's page, checks, LOC chart, session import                           |
| `add.tsx`      | adding a project and its import report                                        |
| `settings.tsx` | the settings page and its sections                                            |
| `usage.tsx`    | the usage page                                                                |
| `tray.tsx`     | the context tray                                                              |
| `stt.ts`       | dictation: mic, voice detection, the `Engine` seam, model settings            |
| `hotkey.ts`    | browser-local dictation shortcut storage, recording, matching and labels      |
| `parakeet.ts`  | the in-browser Parakeet engine, loaded with `import()` as its own chunk       |
| `api.ts`       | API types and fetch helpers                                                   |
| `app.css`      | styles                                                                        |

Keep colors as the tokens at the top of `app.css` so dark mode keeps working. A new settings section is a
component plus an entry in `settingsSections`, with its own Save and endpoint.

Ideating chats omit `mode` from JSON. Show the icon-only Think / Build switch when its handler exists,
not when `mode` exists; Think is ideating and Build is `implement`. Its track matches the 40px run
buttons. Effort changes apply between turns and must not interrupt a running agent.
There is no send button: Enter sends. While a turn is live, a pulsing run bar above the reply box
shows what the agent is doing, with the turn's run time at its top right.
Chat actions live in a wrapping bar above the reply box, outside the scrolling messages. Keep the bar
available in the Changes view too, so the Chat button stays in the same place.

Dictation shortcuts are opt-in and saved per browser in Settings → Dictation. The shortcut targets the
focused or last-focused composer (first visible composer if neither exists). Its second press waits for
all transcription before sending; failed transcription keeps the draft. Clicking the mic only stops,
without sending. Navigation or unmounting must never submit a dictation draft.
