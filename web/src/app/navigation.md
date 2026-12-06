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
a picked row lasts only for that visit. Sidebar rows, either **+** and the number keys refocus it
on repeated use.

Overview is one column for a project: **Ended** chats, **Queued** work and **Running** chats, then
the picked chat over the command bar. Ended lists recently merged or closed chats by why they
ended, with previously imported conversations as one bucket. Ended and Queued open and close from
their heading bars, and picking a chat closes both. See [work behavior](../tasks/work.md).

Running is one row per chat. A chat sits at its server-assigned seat until it closes and the next
chat takes the first free seat. Each row shows the chat's model as its slot icon, its seat, name,
state, merge state and attention reason, then tokens, working time and lines changed. Two block
strips fill one block per power of ten, like commit edit bars: tokens from 1K to 1B, then lines the
chat's commits changed from 1 to 10,000, green for the share added and red for the share deleted.
Ranges are set in Limits. Once an idle chat has merged every commit and nothing waits on the
person, the row ends in a **Close** button. With commits waiting and nothing else for the person,
it is **Merge & close** instead; other rows have neither.

Clicking a row, running or ended, picks it. The picked chat opens in a pane under the rows that
fills the rest of the view; the lists below follow on scrolling. Picking is the only in-page action:
the pane's Open link is the one way to the chat page. The pane is only the conversation and what waits on you,
since the row is its header: see [the Overview pane](../chat/chat.md#overview-pane). The command
bar replies to it, with Stop while it works. **New chat** returns it to a new chat in that project.
In Overview and standalone Chats, **Option+N** focuses the new-chat composer and **Option+W**
closes the selected chat, merging its commits first when it has any to land. Outside text fields,
**Left** and **Right** move between rows, **Shift+1–9** selects the chat in that numbered seat,
**Enter** focuses the composer and **1–9** pick proposal options. **Escape** leaves the composer.

The project's guide holds no seat: its row sits first in Running and isn't counted or reached by
Left, Right or Shift+1–9. With no guide open the row reads **Guide**. Clicking it or pressing
**Option+G** selects the guide in the command bar, reopening its conversation if it was closed.
Discuss priorities there. The guide sees recent base commits and open queue titles and can file
independent tasks for approval. Guide turns stay in Think. Approved tasks start in separate worker
chats through Start or opt-in [automatic dispatch](../tasks/work.md#automatic-dispatch).

**Ended** lists the project's past chats newest first, one select narrowing them to merged, work
left, no commits, guide or imported, and one box that filters by name as you type and searches all
history on Enter. A chat that ended since the last review carries a dot; **Mark reviewed** clears
them and remembers the moment for that project in this browser. The first review covers seven days.
