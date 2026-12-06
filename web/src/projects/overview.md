# Overview layout

The project Overview is a main column beside an ended-chat pane. The main column holds Running,
the picked chat or task, and Queued; the pane on the right lists the project's past chats. Below a
900px station width the pane sits above the main column instead. Every section is always shown;
an empty one is its heading and a one-line note.

While a chat or task is picked, the pane is the last thing above the command bar and fills the
height, Running keeps its rows up to about eight before it scrolls, and Queued and Ended fold to
their heading with the count. Clicking a folded heading opens that one list in place; the next
pick folds it again. Nothing picked, the column scrolls as one with every list open.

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
reopens it; imported chats show a read-only note instead of a composer. A picked task fills the
pane instead, with its abstract, its model icon and the chats around it; the command bar's buttons
are its actions, Enter sends the primary one with the typed note, and Edit opens the form in the
pane. The pane's Open link in its corner is the one way to the chat page.

## Ended pane

Every ended chat falls into one bucket in `bucketOf`: merged, work left (closed with commits that
never landed), no commits, guide, or imported. The pane lists them newest first, keeping the latest
30 of each bucket, and one select narrows the list to a bucket for the visit. One box filters the
loaded rows by title or short name as you type; Enter hands the text to the project's history
search for the rest. Rows pick like running ones.

A chat that ended after the person last marked the pane reviewed carries a dot before its name.
Mark reviewed, with the count of fresh rows, moves the marker to the latest of them, kept per
project in `exo.overview.reviewed.<slug>`: the one preference the Overview stores. The first review
covers seven days.
