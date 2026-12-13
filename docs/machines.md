# What runs where

exo names four roles, so that a chat, a card or a failure can say which machine it is about.
One binary plays every role, chosen by command. **Settings → Rules → Machines** shows all of them.

**Home** is the exo you are talking to: exactly one. It owns history, settings, secrets, approvals,
merges, the repos of record and the UI, and is all a browser ever connects to. `exo serve` is this
role when the installation owns Home. The Machines page shows where it listens and how it is
running. Home can transfer its history, settings and repo branches to one idle device at a time.

**Runners** are where a chat executes: a place that can hold a worktree, run the agent and exo's
checks, and reach Home's MCP endpoint. Today there are two, this machine and a Podman container on
it, which the `Sandbox` interface in `internal/app/sandbox.go` abstracts. A chat picks its runner when
it starts and keeps it for life. The pick comes, in order, from the new-chat composer, the project's
**Run new chats** setting, and the default under Machines. Each open chat shows its runner beside its
model, and the Machines page counts the open chats on each runner. Planned runners, a pod on RunPod,
a sandbox service or another machine of yours running `exo runner`, slot into the same list.

**Devices** are where you are: a laptop's browser, a phone with Siri, a machine with tools a
container lacks. The standard setup is Home on a server box and you on a laptop or phone, so
everything you must see or click has to reach you over the tailnet: a page, a link, a preview
server. Nothing may assume you sit at Home's machine, open a browser there or follow a loopback URL.
A device can hold a browser sign-in cookie, a voice token or the address of Home. Your tailnet is your set of devices:
exo keeps no registry of them, since [Tailscale](https://tailscale.com) already names each machine,
gives it a certificate and says whether it's online. The Machines page lists the peers and whether
exo is on them. Home's own machine runs approved `host_run` scripts; the card names it. An idle device
runs the MCP servers its own clients set up, such as a desktop app's, when a chat on Home asks (see
[MCP servers](../internal/app/mcp_servers.md)). A `host_run` helper on another device, so a Linux Home
can ask a Mac to build, is planned. Each chat's
[preview server](preview.md) is published to your devices through Tailscale Serve on the chat's port.

## One Home

Install exo on the second machine while Home is online. With Tailscale active, exo discovers Home
and remembers its address. The second machine runs in idle mode and its local address and
`exo open` send your browser to Home. Sign in there using Home's remote sign-in link if this
browser needs one. An idle device stays idle when Home is offline and checks for a new address
when Home moves. Its normal operation leaves the history database unopened.

exo uses Tailscale Serve for HTTPS, and defaults `public_host` to the local tailnet name.
The Machines page shows setup errors, and the installer prints them after starting exo; on Linux it
grants this user Tailscale's operator permission, which Serve needs. A fresh install that has never found Home can start a new
Home if all peers are unreachable. Discovery alone cannot tell an offline Home from a new tailnet,
so install additional devices while Home is reachable. When such an install later finds Home and
nobody used it, no project, chat or secret, it drops that first run's state so it can receive a move.

## Moving Home

In **Settings → Rules → Machines**, choose **Make <device> Home** for an empty, idle installation
linked to this Home. Both installations need to be online, reachable through Tailscale Serve and
owned by the same Tailscale account. Shared and tagged devices cannot receive a move. When an idle
device shows no button, its line says which of these it fails.

Wait for active turns, tool calls and checks to finish. exo pauses new work, shelves open chats
and writes a local backup under `~/.exo/backups/`. It streams that bundle to the selected device.
The receiver checks the sender's identity with `tailscale whois` and confirms the transfer with
the sending exo. It stages the imported history and settings, and checks out repos in a dedicated
folder under the device's first scan directory. Existing checkouts stay available on both machines.
The bundle includes each repo's base and exo chat branches. Other branches and uncommitted changes
outside shelved chats stay in their original checkouts.

If the transfer fails before the receiver prepares the bundle, the source resumes as Home and
shelved chats can be reopened. After preparation, the source records retirement, clears its live
exo state on restart and becomes an idle device. The receiver waits for explicit proof of retirement
before opening its staged state as Home. After a connection loss during that step, both sides
keep their recorded roles and the receiver retries when the source is reachable. The browser
follows the new Home. Host sign-ins for `gh`, `claude` and `codex` are per machine.

Backups are private files and can contain credentials. `exo restore` is for recovery into an
empty installation and refuses while the source or another Home on the tailnet is reachable.
A restore during an outage requires knowing the old Home is gone before bringing the recovered
installation online.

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
