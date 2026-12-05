# Overview layout

The project Overview is a main column beside an ended-chat pane. The main column holds Running,
the picked chat, Queued and Recap; the pane on the right lists the project's past chats. Below a
900px station width the pane follows the main column and the whole body scrolls as one.

## Running layouts

The station head offers Tiles or List for the Running section, kept in `exo.overview.layout`.
Tiles are the fixed-size blocks with token and line block rows. List puts each chat on a `ChatRow`
from `chat-rows.tsx`: seat, name, state chips, the needs-you note under the name, then tokens,
working time, lines over commits, the block rows shrunk to a strip, and when it started. The Close
or Merge & close action sits at the row's end. The guide and New chat take the first and last rows.

Seat shortcuts, arrow keys and selection work in both layouts: the keyboard handler finds pick
controls by the `data-pick` attribute, which both the tile's body button and the row's carry.

## Ended pane

Every ended chat falls into one bucket in `bucketOf`: merged, work left (closed with commits that
never landed), no commits, guide, or imported. The pane's chips toggle buckets and show each one's
count; the shown set is kept in `exo.overview.ended` and starts as merged plus work left. A find box
filters by title or short name. The list shows the latest 30 of each shown bucket, newest first;
Search all opens the project's history search for the rest. Hidden sections are kept in
`exo.overview.hidden`, where the pane's old name "merged" still reads as "ended".
