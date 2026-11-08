# Project history and navigation

Task events refresh only tasks; history retains rows and depth, accepting only its newest refresh. Sidebar handles, move buttons and arrow keys reorder projects globally; overview and number shortcuts follow.
Archived projects stay out of sidebar, number shortcuts and active Overview groups; Overview offers reactivation.
Commit lists share square-root-scaled green/red edit bars (64px at 1,000, capped with 1k+ above that) in util.tsx; exact counts use instant styled tooltips and accessible labels. Project chart and commit rows share hover by SHA. Its x-axis toggle saves per project; LOC, lanes and hover share commit or elapsed-time spacing.
