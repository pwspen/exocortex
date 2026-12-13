# Features


- Start new repos, or import local or GitHub ones with a report of current check failures first.
  New repos can be private GitHub repos, and Sync keeps a repo of yours pulled and pushed; public repos push when you press Push.
- Chats use worktrees and checked merges: Close lands a chat's commits, Shelve keeps them on its branch, and a project can merge every clean turn instead. Chats shelve once read and idle. Auto picks by quota.
  Approval records retain the authorized scope on each chat. Proposal approval enters Build, and the chat stays there once the task lands; Propose plans returns to Think. Reopening merged chats uses the current base; closed chats retain their branch.
- Archive projects to hide them from navigation while retaining all state; the sidebar's Projects page lists active and archived projects with Archive, Reactivate and Remove, beside the add form. Queued work and chat expiry pause while archived.
- Think and Build share permission policies. One attention queue covers every project, including paid approvals.
  Review stages, starting with a decision model, approve routine requests first, so only uncertain ones wait for you.
- Approve concrete abstracts for immediate or future work. Agents capture deferred goals with queue; Each project’s Overview queues work beside its chats, requires human approval, supports manual or quota-paced starts, and ages out stale work.
- Overview places running chats as rows and the selected conversation or task above the queue, with ended chats in a box above them bucketed by how they ended: merged, work left, no commits, guide or imported. One select and one box narrow the pane, Enter in the box searches all history, and a dot marks chats ended since the last review. Everything on the page is picked in place; the pane's Open link leads to the chat page.
- Every language gets a formatter, linter, type checker and test runner, with optional autoformat and lint fixes that run before the checks after each turn, and locked dependencies must be a week old. A project's mise.toml tools table declares its languages, and an advisory check types it against the catalog. Passing tests record coverage per file, shown on the History tab's code map and chart.
- LOC is counted with scc, which exo installs itself, and its chart can stay current in your README.
- Typing or dictating a codeword into a message box sends it.
- A phone on your tailnet reaches exo over HTTPS through Tailscale Serve, signing in from a QR code.
- A Siri Shortcut runs exo by voice with the phone locked: reply, stop, allow or deny, pick an option,
  start or switch chats, and hear replies and questions read aloud, through a token scoped to the voice routes.
- Commit descriptions should grow roughly with log(added + deleted lines). After turns, commits of 100+ lines with fewer than 10 × log10(edits) words receive an advisory check warning; this never blocks a commit or requests an automatic rewrite.
- Tokens, API cost and agent-specific subscription limits are tracked per chat, with quota and budget gauges in the sidebar.
- Every project's goal is read from its README and shown first on the Overview, with a nudge when none is stated; a private goal in Settings covers repos whose README isn't yours.
- One event ledger in private history records landed commits, merges and check runs as they happen, and a metrics view presents token usage and the person's corrections in the same shape, so any day series or cross-project rollup is one query.
- Each project's History charts friction: the person's denials, dismissed work and chats closed unmerged, per landed commit, with a list that links each correction to its chat and a Review friction button that starts a chat to find their common causes.
- Redacted chat history lives in private SQLite storage, with shared user/agent search,
  conversation exports and opaque commit references. Resume artifacts stay alongside it.
- Agents get the READMEs above their folder, and a tray shows what each message adds, with token counts.
- A Machines page names what runs where: Home, the runners chats execute on, your devices and rentals. Each chat shows its runner, chosen per chat, per project or by default.
- Agents rent RunPod GPUs through SkyPilot after you approve, and connect over SSH.
- Agents in a container can ask to run one script on your own machine, such as a macOS-only build; each runs only after you approve it, and every request is logged.
- Repos can host their own pages, on a separate origin from the app, and agents see frontends headless.
- Project commands are tasks in each repo's mise.toml, which you, agents and exo run the same way; new projects start with the standard ones and an advisory check names what a project lacks.
- Every project's web interface is its preview task. exo runs it per chat on the chat's own port, publishes it on your tailnet as its own HTTPS origin, links it from the chat header and can open a tab on the devices you choose; the agent restarts it through a tool and sees the same server.
- A project's long-lived services, declared in its exo.json, run on Home from the merged checkout as systemd user units on fixed tailnet ports, restart after a merge changes the project, and have start, stop and open buttons on the project Overview; agents run them through a tool.
- Decisions and small tasks each pick a provider on the machine or in the cloud. All harnesses name chats through Small tasks.


See [the guide](guide.md) for usage and configuration.
