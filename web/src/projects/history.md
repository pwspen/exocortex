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
returns to an enclosing folder. Exo keeps the file counts for the current tree in memory and stores
only aggregate counts for history.

Lines of code, Commits and Usage share 7D, 30D, 90D, All and inclusive custom dates. The file
map always shows the current tree. LOC shows ending size and net change from the opening tree,
including language counts and changes. Sampling happens inside the selected dates.

Commits shows the count and number of active UTC days on the base branch’s first-parent history,
scoped to the project folder. Usage shows recorded project chat turns and stacks input, output
and cache-write tokens. Cache reads appear separately, consistent with the Usage report.
Both plots include quiet periods and group into calendar weeks (Monday start), months or years
as the range widens. Hover or focus a bar for exact dates and totals. Left and right arrows move between bars.
