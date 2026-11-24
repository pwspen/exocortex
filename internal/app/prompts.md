# Role prompts

What exo tells the project guide and workers is editable text, not code. `prompts.go` holds one
descriptor per prompt with its default; the Agents settings page shows them under **Prompts**,
beside the Guide and Worker roles, and a project's settings page shows the same fields as overrides.

Resolution is by level: the project's text, else the global setting, else the default. An empty
field means the level below, and every field shows what it would get as its placeholder. Saving
the global section drops empty values from `config.json`; a project with no overrides saves no map.

The four prompts and where they enter a chat:

- **Guide system prompt** opens a guide chat's system prompt, followed in code by the folder
  guidance and the project's check policy.
- **Guide refill message** is the automatic turn that asks the guide to fill the queue. `{batch}`
  is replaced by the number of tasks dispatch wants.
- **Worker start message** opens a worker chat, with the approved abstract appended after it.
- **Worker resume message** is the automatic turn that resumes an approved task after a pause.

What stays in code, so editing can't remove it: the approved abstract, the "Approved abstract
(continue within this scope)" framing each worker turn carries, the check policy, the folder
guidance and the README stack. Approval of queued work is enforced by the queue and the guide's
`approve` tool policy, not by prompt text, so a prompt that omits it changes what agents are told,
not what they may do.

System prompts are fixed when a chat starts and reused on resume, so a changed guide prompt reaches
the next guide chat, not an open one. Messages apply to the next dispatch.
