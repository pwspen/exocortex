# Prompts and context

Everything exo tells agents is a registry of segments in `prompts.go`, one descriptor per piece of
text with its key, label, default, where it enters a chat and whether it's editable. Editable
segments are settings: the Context settings page shows them in the order and cases they appear,
and a project's settings page shows the same fields as overrides. Locked segments are built in
code from project state and carry the reason they stay there.

Resolution is by level: the project's text, else the global setting, else the default. An empty
field means the level below, and every field shows what it would get as its placeholder. Saving
the global section drops empty values from `config.json`; a project with no overrides saves no map.
Segments marked global serve exo itself, such as the decision and voice-routing system prompts,
so project forms leave them out and a project value for them is ignored.

Where segments enter:

- **System prompt.** The worker briefing is the history, modes, commit style, documentation,
  folder, cost, browser, host_run and choices segments in order, with the locked check policy and
  private goal after the history segment and the README stack last. The private goal is sent only
  when the project's settings hold one; a goal in the README arrives in the stack (see goal.go). The guide gets its own system prompt, then the
  folder guidance, check policy and README stack. `systemPrompt` assembles both; paragraphs are
  joined with blank lines.
- **Turns.** The worker start message opens approved work, with the abstract after it; later turns
  carry the abstract framed as the scope. Guide turns carry the project context, and the refill
  message when dispatch asks for tasks, with `{batch}` replaced. Every turn may carry attached
  context, unanswered calls, the codeword or voice note, picked options and the propose request.
- **Hooks.** The commit nudge, followed by the commit description guidance, comes from the stop hook
  or exo's own nudge. The stop hook runs without loading the app and a worktree can belong to
  nested projects, so it reads the global texts. The README hook never loads settings.
- **Tools.** The descriptions of exo's own MCP tools and the reply to ask and propose. Guides see
  queue described as task filing and no propose.
- **Models.** System prompts for exo's own calls: a chat model deciding a request and voice routing.

What stays in code: the approved abstract and its framing, the check policy, the README stack and
hook, the guide's project context, picked options and the voice routing intents. Approval of
queued work is enforced by the queue and the guide's `approve` tool policy, not by prompt text, so
a prompt that omits it changes what agents are told, not what they may do.

System prompts are fixed when a chat starts and reused on resume, so a changed segment reaches the
next chat, not an open one. Turn, hook and tool texts apply from the next message or listing.
