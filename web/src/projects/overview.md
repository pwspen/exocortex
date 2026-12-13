# Overview layout

The project Overview is one column: Ended and Queued as boxes, then Running, then the picked chat
or task, over the command bar. Every section is always shown; an empty one is its heading and a
one-line note.

Ended and Queued are the same box: a heading bar with the count that opens and closes the list
when clicked anywhere. Both start closed; each remembers its own state for the visit. Picking a chat or task does
one thing to them: it closes both. The pane is then the last thing above the command bar and fills
the height; Running keeps its rows up to about eight before it scrolls, and an opened box keeps
room for its rows. Nothing picked, the column scrolls as one.

## Services

When the project's `exo.json` declares [services](../../../docs/services.md), a Services box opens
the column, above Ended. It is always open and lists each service as a `ServiceRow` from
`services.tsx`: name, a state chip whose tooltip carries the detail, when it started, then Open in a
new tab while it is up, Start or Restart, and Stop while the unit runs. A refusal or failure shows
under the row, and the journal tail folds under it. Buttons post to the project's services routes;
the box re-renders from the `projects` event like the rest of the page. A project without a
declaration has no box.

## Running

Each chat is a `ChatRow` from `chat-rows.tsx`: seat, name, state chips, the needs-you note under
the name, then tokens, working time, lines over commits, the token and line block rows shrunk to a
strip, and when it started. The Close or Merge & close action sits at the row's end, and only
there: it appears once the chat is idle with nothing else waiting on the person. The guide and New
chat take the first and last rows. Clicking a row picks it into the pane below; nothing on the
Overview navigates away.

Seat shortcuts and arrow keys find pick controls by the `data-pick` attribute on the row's button.

## Picking

Every row on the Overview, running or ended, and every chat a task names is picked in place: the
pane under Running shows the chat and the command bar replies to it. Replying to an ended chat
reopens it; imported chats show a read-only note instead of a composer. A chat sent from the
Overview's new-chat composer holds a Starting row, then is picked once the server has it. A picked task fills the
pane instead, with its abstract, its model icon and the chats around it; the command bar's buttons
are its actions, Enter sends the primary one with the typed note, and Edit opens the form in the
pane. The pane's Open link in its corner is the one way to the chat page.

## Ended

Every ended chat falls into one bucket in `bucketOf`: merged, work left (closed with commits that
never landed), no commits, guide, or imported. The pane lists them newest first, keeping the latest
30 of each bucket, and one select narrows the list to a bucket for the visit. One box filters the
loaded rows by title or short name as you type; Enter hands the text to the project's history
search for the rest. Rows pick like running ones.

A chat that ended after the person last marked the pane reviewed carries a dot before its name.
Mark reviewed, with the count of fresh rows, moves the marker to the latest of them, kept per
project in `exo.overview.reviewed.<slug>`: the one preference the Overview stores. The first review
covers seven days.
