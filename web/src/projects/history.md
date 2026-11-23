# Project history and navigation

Open the project's **History** tab to see code plots and recent commits together. The commit list
sits beside the plots on wider screens and below them on narrow screens. It retains rows and
depth while refreshing, accepting only its newest response.

Commit lists, including the sidebar's, share green/red edit bars in shared/components.tsx with one block per power of ten up to the commit size limit (+100 fills two blocks); counts over the limit are outlined; exact counts use instant styled tooltips and accessible labels. Project chart and commit rows share hover by SHA. Its x-axis toggle saves per project; the chart and hover share commit or elapsed-time spacing, with sampled commits at their real position.

Commit details link to the locally stored conversation when its opaque Exo-Chat trailer resolves,
with recorded commit associations as a fallback for older history.

The Code card opens on Lines of code. The buttons switch plots within a fixed-height panel that
scrolls when needed. Each plot keeps its controls and navigation state while hidden. To add a plot,
add its id, label, and content to the list passed to CodePlots.

Code by folder and file shows a circle pack of the current base-branch tree, rooted at the project
folder. SCC supplies each file's code lines using the same filters as LOC history. File area is
proportional to code lines. Folder circles enclose their children and show the sum of their lines.
Hover a circle to see its path and count, and click a folder or use the list to zoom. The breadcrumb
returns to an enclosing folder. Exo keeps the file counts for the current tree in memory and stores
only aggregate counts for history.

Commits per day shows the last 30 UTC calendar days, including today and days without commits.
Counts use committer dates from the base branch's first-parent history, scoped to the project
folder, before sampling for the lines-of-code plot. Hover or focus a day for its date and count.
