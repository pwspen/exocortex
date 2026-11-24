# Navigation and project Overview

The bare URL opens the first active project in sidebar order, then falls back to Chats or Projects.
Sidebar handles, move buttons and arrow keys reorder projects and their number shortcuts.
While any of a project's chats are working, its row shows a line under the name: "running:" and
one model icon per working chat. The line is gone when none are working. Its chats and queue are opened from the project's Overview.
Archived projects are left out of the sidebar and shortcuts. Usage gauges live at the foot of the
sidebar, with **Projects** above Settings.

**Projects** lists active projects, then archived ones, then the forms to create or import a
project (`#/add` still opens it). It is the only place to archive, reactivate or remove a
project. Inspecting a repo replaces the page with its report until it is added or you go Back.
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
fixed size and show the chat's model as its slot icon, the chat state, merge state, time, name and
latest activity or attention reason. Once an idle chat has merged every commit and nothing waits
on the person, the activity line becomes a full-width **Close** bar; other tiles have none.

Clicking a tile picks it and double-clicking opens the chat. The command bar shows the picked
chat's last reply, proposals, approvals and actions. **+** returns it to a new chat in that project.
In Overview and standalone Chats, **Option+N** focuses the new-chat composer and **Option+W**
closes the selected chat through the standard Close action. Outside text fields, **Left** and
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
