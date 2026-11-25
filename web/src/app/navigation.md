# Navigation and project Overview

The bare URL opens the first active project in sidebar order, then falls back to Chats or Projects.
While any of a project's chats are working, its row shows a line under the name: "running:" and
one model icon per working chat. The line is gone when none are working. Its chats and queue are opened from the project's Overview.
Archived projects are left out of the sidebar and shortcuts. Usage gauges live at the foot of the
sidebar, above Settings. **Manage** beside the Projects heading opens the Projects page.

**Projects** lists active projects, then archived ones, then the forms to create or import a
project (`#/add` still opens it). It is the only place to archive, reactivate or remove a
project. Handles, move buttons and arrow keys on its active rows set the sidebar order and
number shortcuts. Inspecting a repo replaces the page with its report until it is added or you go Back.
The button beside Settings opens the theme presets and token color picker.

A project opens on **Overview**. **History** shows code plots and recent commits. **Settings**
holds project checks, toolchains, sync, restart and dispatch controls. Tabs have their own
links and support browser Back and Forward.

Chats sits above Projects and uses the same workspace layout for standalone conversations.
It does not occupy a numbered project shortcut. Like a project's row, its row has a **+** beside the
name. Overview always opens on a new chat with the cursor in its composer, however it is reached;
a picked tile lasts only for that visit. Sidebar rows, either **+** and the number keys refocus it
on repeated use.

Overview shows **Queued** work, **Running** chats and **Merged** conversations for one project.
Merged lists up to 30 recently merged or closed chats, followed by previously imported
conversations. Each section toggles from the head and stays hidden per browser. Queued and Merged
scroll inside fixed-height boxes. See [work behavior](../tasks/work.md).

Running shows one horizontal strip of tiles. A chat sits at its server-assigned seat until it
closes. Empty seats stay as dashed holes and the next chat fills the first hole. Tiles keep a
fixed size and show the chat's model as its slot icon, the chat state, merge state, token count, name and
latest activity or attention reason. Under that, two rows of blocks fill one per power of ten,
like commit edit bars: tokens from 1K to 1B (hover adds working time), then lines the chat's
commits changed from 1 to 10,000, green for the share added and red for the share deleted. Ranges
are set in Limits. Each row spans the tile, with a wider gap wherever a comma goes. The line row's
space stays empty until the first commit, so the tile doesn't move when it lands. Once an idle chat has merged every commit and nothing waits
on the person, the activity line becomes a full-width **Close** bar. With commits waiting and
nothing else for the person, it becomes a **Merge & close** bar instead; other tiles have neither.

Clicking a tile picks it and double-clicking opens the chat. The picked chat opens in a pane under
the tiles that fills the rest of the view; the lists below follow on scrolling. The pane is only the
conversation and what waits on you, since the tile is its header: see
[the Overview pane](../chat/chat.md#overview-pane). The command bar replies to it, with Stop while
it works. **+** returns it to a new chat in that project.
In Overview and standalone Chats, **Option+N** focuses the new-chat composer, **Option+W**
closes the selected chat and **Option+M** merges it when it has commits to land. Outside text fields, **Left** and
**Right** move between tiles, **Shift+1–9** selects the chat in that numbered seat, **Enter**
focuses the composer and **1–9** pick proposal options. **Escape** leaves the composer.

The project's guide holds no seat: its tile sits first in Running, split from the workers by a rule,
and isn't counted or reached by Left, Right or Shift+1–9. With no guide open the tile reads
**Guide**. Clicking it or pressing **Option+G** selects the guide in the command bar, reopening its
conversation if it was closed. Discuss priorities there. The guide sees recent base commits and open queue
titles and can file independent tasks for approval. Guide turns stay in Think. Approved tasks
start in separate worker chats through Start or opt-in [automatic dispatch](../tasks/work.md#automatic-dispatch).

**Recap** shows changes since the last review, including merges in chats that are still open
and attempted work that closed, paused or needs help. Expand a row for the approved scope
and links to the chat and landed commits. Runtime and tokens are chat totals. Runtime counts
working time and excludes waits on the person. Older chats may have no runtime recording.
The first recap covers seven days. **Mark reviewed** remembers the latest displayed activity
for that project in this browser.
