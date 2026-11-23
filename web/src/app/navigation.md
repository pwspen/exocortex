# Navigation and overview

Sidebar handles, move buttons and arrow keys reorder projects globally; overview and number shortcuts
follow. Archived projects stay out of the sidebar, number shortcuts and active Overview groups;
Overview offers reactivation. Usage gauges live at the foot of the sidebar. The button beside
Settings opens a theme popover: presets (System, Light, Dark, Nord, Claude Code and saved ones) and a color picker
for every color token, remembered per browser.

Chats sits above Projects with a global New chat action. Overview groups its conversations separately;
it does not occupy a numbered project shortcut. See [chat behavior](../chat/chat.md).
Clicking Chats, New chat or a project's **+** focuses the composer, including on repeated clicks.

Overview is the command station for every chat in every project. Its sections are **Queued**
(unstarted work), **Running** (every open chat) and **Merged** (the 30 chats that merged or closed
last). Each toggles from the head and stays hidden per browser; toggling is the only thing that may
move the layout. Queued and Merged are fixed-height boxes that scroll inside, so rows coming and
going never move anything else. Nothing on Overview expands into the page flow.

Running is one row per active project, Chats first, every row shown even when empty. A chat sits at
its seat, a number the server assigns per project when it starts or reopens: the lowest one no open
chat holds. It keeps that seat until it closes; empty seats stay as dashed holes, and the next chat
fills the first hole. Tiles are one fixed size: seat, state chip in words (colored as the sidebar
dots), merge state, time in that state, name, and what it last did or why it needs you. State changes
a tile's color, never its place.

Clicking a tile picks it; double-click opens the chat. The command bar below has a fixed-height
strip for the picked chat (its error, asks, tool approvals and proposal beside its last reply, with
Stop, Merge, Close and Open chat) and one composer that replies to it. **+** at a row's end, or a
chat ending, points the composer at a new chat in that project instead. Outside text fields, arrows
move between tiles, **n** picks the next chat that needs you, Enter focuses the composer, 1–9 pick
a proposal's options and Escape leaves the composer. Archived projects' work and chats stay off the
page; Overview offers reactivation. See [work behavior](../tasks/work.md).
