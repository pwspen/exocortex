# Project history and navigation

Open the project's **History** tab to see code plots and recent commits together. The commit list
sits beside the plots on wider screens and below them on narrow screens. It retains rows and
depth while refreshing, accepting only its newest response.

Commit lists, including the sidebar's, share green/red edit bars in shared/components.tsx with one block per power of ten up to the commit size limit (+100 fills two blocks); counts over the limit are outlined; exact counts use instant styled tooltips and accessible labels. Project chart and commit rows share hover by SHA. Its x-axis toggle saves per project; the chart and hover share commit or elapsed-time spacing, with sampled commits at their real position.

Commit details link to the locally stored conversation when its opaque Exo-Chat trailer resolves,
with recorded commit associations as a fallback for older history.

The Project history card opens on Lines of code with the last 30 UTC calendar days selected. The buttons switch plots within a fixed-height panel that
scrolls when needed. Each plot keeps its controls and navigation state while hidden. To add a plot,
add its id, label, and content to the list passed to CodePlots.

Code by folder and file shows a circle pack of the current base-branch tree, rooted at the project
folder. SCC supplies each file's code lines using the same filters as LOC history. File area is
proportional to code lines. Folder circles enclose their children and show the sum of their lines.
Hover a circle to see its path and count, and click a folder or use the list to zoom. The breadcrumb
returns to an enclosing folder. Exo stores each counted tree's lines by file beside the LOC cache,
one JSON file per tree, so both the current map and its history read from disk. When the tests
check has recorded coverage, files and folders are tinted from red to green by their covered share,
counts show the percentage, and the title says which commit was measured if the base tree wasn't.
The Lines of code chart draws coverage as a dashed line on its own 0–100% scale through the
commits whose tests ran, with the latest percentage in its header and in the hover tip.

Code over time replays the same map across the sampled commits of the selected range. The
code-frames route sends each sampled commit's file counts as changes from the one before, and
the browser lays every frame out from the previous frame's positions: a bubble is pulled towards
where it was and pushed only as far as its grown or shrunk neighbours require, heavier bubbles
giving way less; new files slide in from the folder's edge and removed ones shrink away in place.
A folder with no earlier layout is packed fresh. The scale is fixed to the largest frame so the
map grows into the view. Drag the slider or press Play to run the range in about 15 seconds;
click a folder to follow it, with the breadcrumb returning up. Save video records one run of the
visible folder from a canvas with MediaRecorder, in the page's colours, and downloads it as
WebM (or MP4 where the browser only records that). Commits still being counted are reported
and the frames reload when counts land.

Lines of code, Commits and Usage share 7D, 30D, 90D, All and inclusive custom dates. The file
map always shows the current tree. LOC shows ending size and net change from the opening tree,
including language counts and changes. Sampling happens inside the selected dates.

Commits shows the count and number of active UTC days on the base branch’s first-parent history,
scoped to the project folder. Usage shows recorded project chat turns and stacks input, output
and cache-write tokens. Cache reads appear separately, consistent with the Usage report.
Both plots include quiet periods and group into calendar weeks (Monday start), months or years
as the range widens. Hover or focus a bar for exact dates and totals. Left and right arrows move between bars.

Friction counts the person's corrections in the range, stacked by kind: held tool calls they denied,
work requests they dismissed (sync reconciliation requests excluded), and chats closed with commits
that never landed. Each is dated by the correction, using the same buckets as Commits and Usage. The
header shows corrections per landed commit over the range, which is the number that should fall as
exo improves. Below the chart, the newest 200 corrections list their kind, detail and a link to the
conversation, so every count has a route down. **Review friction** starts a chat with that list,
asking the agent to read the chats and name what the corrections share, then propose family fixes or a
goal change rather than one patch per instance. The counts come from SQL over the private history
database, so they cover corrections made before this chart existed.
