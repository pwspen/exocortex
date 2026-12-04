# What runs where

exo names four roles, so that a chat, a card or a failure can say which machine it is about.
One binary plays every role, chosen by command. **Settings → Rules → Machines** shows all of them.

**Home** is the exo you are talking to: exactly one. It owns history, settings, secrets, approvals,
merges, the repos of record and the UI, and is all a browser ever connects to. `exo serve` is this
role, and the Machines page shows its name, where it listens, whether other devices reach it, and
the service running it. Moving Home means moving `~/.exo` and the repos, which `exo backup` and
`exo restore` do; nothing else carries state.

**Runners** are where a chat executes: a place that can hold a worktree, run the agent and exo's
checks, and reach Home's MCP endpoint. Today there are two, this machine and a Podman container on
it, which the `Sandbox` interface in `internal/app/sandbox.go` abstracts. A chat picks its runner when
it starts and keeps it for life. The pick comes, in order, from the new-chat composer, the project's
**Run new chats** setting, and the default under Machines. Each open chat shows its runner beside its
model, and the Machines page counts the open chats on each runner. Planned runners, a pod on RunPod,
a sandbox service or another machine of yours running `exo runner`, slot into the same list.

**Devices** are where you are: a browser, a phone with Siri, a machine with tools a container lacks.
A device holds a sign-in cookie or a voice token and nothing else. Your tailnet is your set of devices:
exo keeps no registry of them, since [Tailscale](https://tailscale.com) already names each machine,
gives it a certificate and says whether it's online. The Machines page lists the peers and whether
exo is on them. Home's own machine runs approved `host_run` scripts; the card names it. A helper on
another device, so a Linux Home can ask a Mac to build, is planned.

## One Home

Install exo on any machine of the tailnet with the same command. Before serving, `exo serve` asks
Tailscale for its peers and probes each one's `/api/home`, the one route anyone on the tailnet may
read, which says whether an exo is Home or idle. Finding a Home, it stays **idle**: its own address
sends the browser to Home, and it looks again every few seconds. Finding none, it is Home. A Home that
moved away leaves `retired.json` naming where Home went, and stays idle for good. That check at the
moment something tries to become Home is the whole rule; there is no pull, only move or backup
(`exo backup`, `exo restore`). With Tailscale present, exo takes its tailnet name as `public_host`
and runs `tailscale serve --bg <port>` itself when nothing is served yet, so the phone and peers reach
it without setup; the Machines page says when that failed and what to run.

**Rentals** are resources a chat uses but does not run on, like the GPUs SkyPilot rents. They are
listed under Machines, apart from runners, so renting a GPU for an experiment stays distinct from
running a chat on a GPU box.

## What each role holds

Home has everything. A runner has a worktree it got over git, the agent's native session, a scoped
agent credential and a token good for one chat; the redacted transcript in Home's history is what
survives it. A device has a cookie. A remote runner must never receive history, `secrets.json` or
exo's API token.

## Changing it

Adding a runner is a `Sandbox` implementation, a catalog entry in `sandbox.go` with a short label for
chips, and nothing in the UI, which draws the catalog. Anything that tells the person where something
happened should name the machine through `hostName()` or the chat's runner label, not say "here".
