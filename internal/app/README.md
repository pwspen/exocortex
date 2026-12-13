# app

Application orchestration, HTTP routes, CLI dispatch and the Host implementation for agent adapters.
Only Main is needed by the root command. Keep application state and lifecycle decisions here;
reusable mechanisms belong in sibling internal packages with explicit inputs and no app dependency.
App construction loads state and dependencies; managed workspace provisioning belongs to explicit server startup.

The core reaches adapters through Runner and Kind; adapters reach it through Host.
Tests isolate EXO_HOME and Git configuration and use fake services; never invoke a real agent.
Only explicit EXO_TEST_CLI subprocesses may dispatch CLI commands from the test executable.
The embedded allowlist lives beside its consumer here.
Read [project commands](../../docs/commands.md) before changing how exo runs a repo's tasks or adds a standard one.
Read [preview guidance](../../docs/preview.md) for preview and image changes.
Read [project services](../../docs/services.md) before changing how services are declared, run under systemd or restarted after merges.
Read [chat plots](plots.md) before changing the plot spec, its capture or how it is drawn.
Read [live events](events.md) before changing what pages are sent or how they stay in sync.

Read [history storage](history.md) before changing persistence, migration, search or commit references.
Read [commands on this machine](host_run.md) before changing host_run or how held calls run and are logged.
Read [request review](review.md) before changing what reaches the person or adding a review stage.
Read [MCP servers](mcp_servers.md) before changing which MCP servers chats get or how their tools are approved.
Read [prompts and context](prompts.md) before changing any text agents get from exo.
Read [voice](voice.md) before changing the voice routes, their vocabulary or what is read aloud.
Read [what runs where](../../docs/machines.md) before changing where chats run or adding a runner.
