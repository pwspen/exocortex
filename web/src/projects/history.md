# Project history and navigation

History retains rows and depth, accepting only its newest refresh.

Commit lists share square-root-scaled green/red edit bars (64px at 1,000, capped with 1k+ above that) in shared/components.tsx; exact counts use instant styled tooltips and accessible labels. Project chart and commit rows share hover by SHA. Its x-axis toggle saves per project; the chart and hover share commit or elapsed-time spacing, with sampled commits at their real position.

Commit details link to the locally stored conversation when its opaque Exo-Chat trailer resolves,
with recorded commit associations as a fallback for older history.
