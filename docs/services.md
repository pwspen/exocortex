# Project services

A service is a project's long-lived process: a dashboard on a real robot arm, a model server, a
bridge to a device. Unlike a [preview](preview.md), which belongs to a chat and dies with it, a
service runs from the merged checkout on Home, on fixed ports, outlives every chat and exo itself,
and is restarted when a merge changes the project. It is the thing the person actually uses.

## Declaring one

`exo.json` at the project root names them:

```json
{
  "services": [
    { "name": "dashboard", "task": "serve", "ports": ["GRPC_PORT"], "idle": "http://127.0.0.1:$PORT/idle" }
  ]
}
```

- `name` is lowercase letters, digits and dashes, unique in the project; at most eight services.
- `task` is the mise task to run, the name when left out. Its contract is the preview task's:
  listen on `$HOST:$PORT`. A project may point a service at its `preview` task, so one server
  serves both the chat previews and the merged service.
- `ports` names extra port variables beside `PORT`, with the same rules as the preview's
  [`ports`](preview.md#ports).
- `idle` is a URL that answers 2xx when a restart is safe now, with `$PORT` and the extra
  variables expanded. Without one, a merge restarts the service at once.

Nothing about frontends or backends: a service is one process with ports. A split project
declares two.

## Ports

Each service's ports are fixed: picked once from the project range the [project address](preview.md#reaching-it-from-your-devices)
uses, from 7801 up, and saved with the project in `projects.json` as `service_ports`. They never
collide with the address or with another project's services. A live service's ports are mapped on
the tailnet through Tailscale Serve, each to itself, so the person opens
`https://<home>.<tailnet>.ts.net:<port>/` from any device and a bookmark keeps working. Without a
public host the link is Home's loopback and the row says so.

## Running

exo asks systemd rather than supervising the process itself. **Start** runs the task as a transient
user unit, `exo-<project>-<service>`, through `systemd-run`: in the project folder of the merged
checkout, with `PORT`, `HOST=127.0.0.1`, the extra ports and exo's `PATH`, brought back after a
crash by `Restart=on-failure`. Logs are in the journal and status comes from `systemctl`. The unit
runs as you, so a USB camera or a serial port works the way it does in a terminal. Services
therefore need Linux and a user instance of systemd; elsewhere the row says they are unavailable.

A start is refused, visibly on the row, when the merged checkout is on another branch than the
project's base or its mise config has no such task. The row shows **Starting…** until the port
answers an HTTP request, then **Up** with **Open** in a new tab, and **Restart** and **Stop** while
the unit runs. A unit that systemd gave up on shows **Failed** with its result. A fresh exo adopts
running units at start and maps their ports again.

## After a merge

A merge whose files touch the project marks each running service stale. One with no `idle` URL
restarts at once. One with an `idle` URL shows **Up, stale** while exo polls the URL every few
seconds; it restarts when the URL answers OK, and after fifteen minutes gives up and leaves a note
on the row for the person to restart it. A stopped service is left stopped. Starting or stopping by
hand clears the stale state.

## Agents

A chat's agent gets the `service` tool with `start`, `restart`, `stop`, `status` and `logs`, run on
Home through the gateway, so container chats reach the same units. It is allowed without approval
by default; **Settings → Tools** can hold it for approval or hide it. The worker system prompt names
the project's services when it declares any, so the agent knows they exist apart from its preview.

## What it isn't yet

There is no build step or artifact hash, so every merge that touches the project counts as a change;
no hardware preflight; no boot autostart, since transient units end with the login session's
systemd when Home restarts; and exo's own restart stays its own mechanism. These are the planned
extensions of this core.
