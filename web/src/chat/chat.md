# Chat behavior

Chat metadata shows the final segment of the stable chat ID with a # prefix. Hover or focus exposes
the full ID in the button's title or accessible name; clicking copies the full ID and confirms with a toast.

Agent Markdown image destinations use the chat image API; local files are captured by the server.

Agent replies, tool approval details and proposal descriptions use the same sanitized Markdown renderer.
Shell approval cards show the decision model's safety score and the threshold when available, plus
a reason when the model could not decide. Auto-approved calls show a compact safety meter alongside
the tool row by the waterfall, with exact values available on hover and to assistive technology.
Tables scroll horizontally in narrow panes instead of squeezing words into tiny columns. Code blocks
retain whitespace and scroll independently. Markdown headings, lists and quotes have local styling.
KaTeX renders inline `$…$` and `\(…\)`, and display `$$…$$` and `\[…\]` math with bundled local fonts.
Code stays literal. Single-dollar math requires non-whitespace inside its delimiters and cannot close
before a digit, so ordinary prices such as `$5 and $10` stay text. Incomplete or invalid equations show
their TeX source. Internal citation tokens show `[source unavailable]` with reference IDs in the tooltip;
the current message format does not provide source URLs. Raw message text is preserved.

Ideating chats omit `mode` from JSON. Chat controls request 1–3 concrete plans for approval. Plans progress from focused fixes to broader structural improvements. Do now starts approved work; Save for later keeps an approved work item without parking the source chat; manual Start opens a fresh execution chat. See [work behavior](../tasks/work.md). Approval scope remains visible in chat metadata. Auto selects an agent once at chat creation; hide effort overrides until a specific agent is selected.
Effort changes apply between turns and must not interrupt a running agent. New chats start at the last browser-local effort position, mapped to the nearest level with each model’s levels evenly spaced from 0 to 1. Without a saved position, use the adapter default or the middle supported level. Initialization submits that actual level before sending is enabled. Existing chats retain their explicit effort; unset chats initialize between turns with the same preference; successful slider changes update the remembered position. Models without effort controls remain unavailable.
There is no send button: Enter sends, and so does the send codeword typed, pasted or dictated into
the draft, which is removed before sending. Only edits trigger it, never a restored draft. During
text composition, the browser handles Enter, and the codeword sends as soon as it appears, even
before dictation commits. The composer then moves focus out and back to end dictation, and drops
input until the composition ends and a moment passes, so the committed text can't refill the box. A codeword send tells the agent the message may be dictated, so it reads past typos
and sound-alike words, and the message is labelled "via codeword". A message spoken through the voice route is labelled "by voice" (see internal/app/voice.md). Sending clears the textarea and saved draft immediately. A failed send puts the draft
back unless a new draft was started. One send is in flight at a time, so a quick second Enter sends
nothing. The shared project and chat composer grows with typed, pasted or restored text,
including wrapped lines, up to half the viewport height. Longer drafts scroll inside the field;
removing text or sending shrinks it again. Resizing the pane recalculates wrapping and height.

Starting a chat from a project's or Chats' Overview stays there: the composer clears and keeps the
cursor so the next chat can follow, and a Starting row holds the chat's place in Running until the
server has it. A failed start's row keeps the error, with Restore to composer (when its draft is
empty) and dismiss.

Starting a chat from elsewhere opens its first message immediately. Starting workspace
stays visible until the create request succeeds, then the chat takes over the same history entry.
A failed start keeps the message, images and context visible and offers to restore them to the
original composer when its draft is empty. Navigating away leaves startup running in that tab.
Returning to the pending page shows its outcome.

While a turn is live, a pulsing run bar above the reply box
says what the agent is doing, with the turn's run time at its top right. Blocked chats show Waiting on you.
Otherwise running tools come first: Running Bash, or Running 3 tools, with each tool underneath by its
description (when supplied), otherwise its name and input, and elapsed time. Between tools it shows the
phase the agent adapter reports: Waiting for the model, Thinking, Writing reply or Preparing Edit call.
Without a phase it says Working. It never repeats the agent's text, which is already in the messages.
Each of the person's messages opens a turn: a rule with "You · time" above a right-aligned bubble with
an accent rail, and the agent's reply starts with an "Agent" label.
Messages follow new output only while scrolled to the bottom. Scrolled up, the pane holds the messages
already on screen, so streaming never moves or re-renders them, and a New output pill brings it back.
The messages get the pane's full height. A chat's title, facts, actions, notices and commits live in a
side column on the right, and a pane under 760px folds that column into a strip across the top. Keep
the actions there in the Changes view too, so the Chat button stays in the same place. The usage
gauges live at the foot of the sidebar, not in a bar across the top. An open proposal gets its own
scrolling column right of the messages at any width, never the footer.
Chat actions use Option+M (merge), Option+W (close), Option+R (reopen), and Option+D
(Chat / Changes), including while typing. Target the focused or last-focused pane; ignore repeats.
Merge and Option+M require a commit the chat hasn't landed yet; keep Merge disabled until then.
Highlighting message text shows a floating **Quote** button above it; clicking it or pressing
Option+Q appends the text to the reply as a `>` blockquote and focuses the composer. Hide the
button once the highlight collapses, and offer neither on read-only chats.
Merge counts the commits it would land when there are several, and turns into a green, disabled
✓ Merged once all have landed. Each commit in the side column and sidebar shows a green tick once
it's on the base and an amber ring before; Overview rows and sidebar lines sum that up per chat.
Opening a chat at a commit (`#/c/<id>/commit/<sha>`) highlights it in the chat's commit list.
Close reads **Merge & close**, with the count, whenever Merge is enabled, and is the primary button
then; a **Shelve** button appears while the chat has commits it hasn't landed. Whether turns merge
on their own is a project setting, not a chat one.
Closed and merged chats keep the same layout and composer as open ones; sending a reply reopens them
first, and Reopen does it without a message. Only imported chats are read-only.
Picking a proposal focuses its reply box; Enter on an option submits, Space toggles.

Standalone conversations live in Chats, a built-in managed scratch repository with reserved identity
`_chats`. It stays outside numbered projects and cannot be archived, removed, reordered or merged.
Add to project starts a linked destination chat with conversation text as background. Choose an
active project or create one through the normal repository creation flow. Stop a live chat first.
Files, attachments and agent sessions stay with the source; implementation approval does not transfer.

## Overview pane

A project's Overview shows the picked chat, running or ended, in a pane with no header or chat
actions: the full conversation from both sides, kept live like the chat page. An Open link in the
pane's corner is the one way to the chat page. Each reply's tool calls fold into one
line, such as "6 tools · 41s · 1 failed", which expands to the usual list. While a turn runs, one line
under the messages says what the agent is doing. Errors, tool approvals, proposals and a one-line
note when checks failed sit beside the messages in a wide pane, under them in a narrow one. Model,
effort, cost, exports, Changes, Shelve, Reopen, commits and other notices stay on the chat page.

Previously imported chats remain read-only. Pick them from the project’s Ended list or open them from search results.

Export Markdown and Export JSONL download saved conversation text without tools, attachments, context
or raw sessions. Review the export before sharing.

The actions start with the chat's preview server: Start preview runs the repo's preview task from
its mise.toml in the chat's sandbox, Restart and Stop appear while it runs, and Open preview links to it in
a new tab once it answers. The facts line says Preview starting, up or stopped, with the failure or
the reason it reaches only Home in the tooltip. See [preview servers](../../../docs/preview.md).
