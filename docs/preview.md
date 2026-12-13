# Preview servers and chat images

A project's web interface is its preview server: the `preview` task in its `mise.toml`, the first of
the standard [project commands](commands.md), which must serve the project on `$HOST:$PORT`. This is
the one visualization channel exo supports, the way languages are limited to supported toolchains,
so exo can run, probe, publish and link every project's UI the same way. Home is a server box and the person works from a laptop or phone, so a
preview is only useful once it is reachable over the tailnet; see [what runs where](machines.md).

## Ports

Every chat gets a loopback port on Home when it starts, `port` on the chat. A container chat's
container is created with that port published to Home's loopback, so the port can't be added to a
container made before chats had ports; such a chat says so and a new chat is the way to a preview.
A chat on Home's machine gets its port on first use. Inside a container the published port reaches
the container's own address, so exo sets `HOST=0.0.0.0` there and `HOST=127.0.0.1` on Home; a
preview task that listens on `$HOST:$PORT` works in both.

A web interface that needs more than one port, a data stream beside its page or a viewer beside a
dashboard, names the extras in the `exo.json` of the main checkout: `"ports": ["GRPC_PORT"]`, each
an uppercase variable other than `PORT` and `HOST`, at most four. Every new chat reserves a loopback
port per name beside `PORT`, published into its container the same way, and the preview task gets
each as that variable. When the preview comes up, every port is mapped on the tailnet, so a page can
reach its stream at the same host on the port the server tells it. The header's **Preview up**
tooltip and the agent's tool result list the extra URLs by name. A name added after a container was
made can't be reserved for that chat; the start says so, and a new chat has it. On Home's machine
the port is reserved on first use. A bad name is refused when a preview starts, with the reason.

Chat ports are ephemeral by design. A process that must keep a port, run from the merged checkout
and outlive chats is a [project service](services.md), declared beside `ports` in `exo.json`.

## Running it

exo runs the preview task, not the agent. **Start preview** in the chat header, or the agent's
`preview` tool with `start` or `restart`, runs it in the chat's sandbox after the worktree's
dependency setup, through `exo command preview`, the supervisor described in
[project commands](commands.md), which ends the task's process group when exo closes its stdin. A
project with no `mise.toml`, or none defining `preview`, is told so in the header and in the tool's
result, with the file to add. The header shows **Preview
starting…** until the port answers an HTTP request, then **Preview up** with an **Open preview**
link, and **Restart preview** and **Stop preview** while it runs. A command that exits reports its
status and the end of its output in the header's tooltip and to the agent.

A preview is started on demand, never for every chat, and dies with the idle sandbox or when the
chat closes; the header then says so and Start runs it again. A restart of exo forgets every
preview. Servers that reload themselves need only Start; one that must be rebuilt, like exo's own,
is restarted by the agent after its change, which the system prompt tells it to do. The agent reaches
the server at `http://127.0.0.1:$PORT/` inside its sandbox with the Playwright MCP browser; its
tool result also carries the URL the person opens, so it can point them to a page worth a look.

## Reaching it from your devices

When exo has a public host, each live preview is mapped on the tailnet through Tailscale Serve as
its own HTTPS port, `https://<home>.<tailnet>.ts.net:<port>/`, and withdrawn when the preview stops.
Each preview is a separate origin from exo and from the other previews, so a page an agent wrote can
never use exo's cookie; Tailscale, not exo, gates who reaches it, which is everyone on your tailnet.
exo remembers the ports it mapped in `preview-ports.json` under its home and withdraws stale ones at
start.

A chat's URL changes with every chat, so each project also has one fixed tailnet port, its
**address**, picked from 7801 up on first use and saved with the project. It shows the preview that
last came up, by pointing its Serve mapping at that chat's `PORT`, so a bookmark always shows the
current work. The header of a chat it shows links **Project address**; another live preview of the
same project offers **Show at project address**, and the agent's `preview` tool has a `show` action.
Every live preview's tooltip says which chat the address shows. When the shown preview stops, the
address moves to another live preview of the project, else it is withdrawn until the next one comes
up. Extra ports keep their chat URLs under the address too: a page tells its own streams' ports. Without a public host, or when Serve refuses, the link is Home's loopback and the header says
it reaches only Home's machine. Turn on **Open a tab when a chat's preview comes up** under
**Settings → Rules → Chats** on a device that wants tabs: it is saved in that browser, and the event
that announces a preview opens one, with a toast when the browser blocks it. See
[live events](../internal/app/events.md).

## exo's own preview

exo's own `preview` task builds and runs `exo preview serve`, a read-only exo over an independent clone
with no background workers, listening on `$HOST:$PORT` and answering to any hostname. Run `exo
preview snapshot` in the host checkout to refresh the private export at
`.exo/preview/snapshot.json`; keep it out of Git. It excludes credentials, settings, sessions and
attachments. Containers read the export directory through a read-only mount, so restart the
preview after a refresh. Containers created before this mount was introduced need to be recreated
once; run the refresh again to make older `.exo/preview.json` exports available. On Home a first
serve seeds a snapshot; in a container with no export it prints the host refresh command and
starts with project metadata and empty history.

## The agent's browser

Claude Code, Codex and pi run Playwright as a local MCP server in the chat's environment: it is the
built-in entry of the managed [MCP servers](../internal/app/mcp_servers.md). Routine calls such as
navigating, inspecting the page, clicking and reading console output run without review. Calls that
evaluate or run arbitrary code require review. The server uses a headless Chromium with an isolated
profile and blocks direct navigation to the exo service port. The first host launch installs the
pinned MCP package and its browser under `~/.exo/tools/playwright` using the dependency age policy.
The container image includes the same version and its system libraries; existing containers may
need to be recreated if they lack them. Screenshots go to the agent and, by default, to the chat's
directory under `$EXO_HOME/playwright`. Agents can attach a worktree screenshot in Markdown to show
it in chat.

Agent Markdown images inside a chat worktree are captured into its saved image store; reads reject
paths and symlinks outside that worktree. Supported raster images are limited to 20 MiB each.
