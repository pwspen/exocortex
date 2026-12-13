# exo

```bash
curl -fsSL https://raw.githubusercontent.com/pwspen/exocortex/main/install.sh | bash
```

You have a fixed attention bandwidth, your technology-based mental exoskeleton, not so much.

The more lopsided the bandwidth ratio is, the worse the problems get. This mostly wasn't a problem before agents: technology like writing and abacus were like shoes, and simple deterministic software of 2010 or so, like a car. Now we have skyscraper-sized mecha robots.

Now we can climb the abstraction mountain to ever higher heights. As you cross the treeline, the foothills, where stuff like function returns gets decided, will necessarily be harder to fully grasp: there is a fog and it gets thicker as you climb.

The goal of exo is to blast the fog away, to let the user keep climbing higher and higher. To do this, exo should continually compress (and get better at compressing):
1. the work occurring, by optimizing observability, visualization, metrics, and tests (and keeping them sacred), and
2. the produced artifact, by standardization: type checkers, autoformatters, linters, and direct LOC minimization refactoring, among other methods.

The user's attention is sacred and the more we're doing, the more actionable each communication with them should be. We should attempt to squeeze the intent out of the user as necessary (by asking and suggesting things).

Some languages have better toolchains than others, and we should prefer the ones with stronger support for these tools, especially as projects get more complex, because they are better at clearing the fog to let us see further.

## Running it

The install command clones to `~/projects/exocortex` (set `EXO_DIR` to change that), builds, and
installs exo as a login service. By hand:
```bash
mise run build        # installs the pinned Go and Node, builds the UI and the Go binary
./exo add ~/projects/my-repo
./exo serve           # http://127.0.0.1:7777; ./exo open signs a browser in
```
The install command needs only git, curl and tar: it fetches [mise](https://mise.jdx.dev), which
installs the Go and Node `mise.toml` pins and, for each project, the toolchains its own tools table
declares. You need [Claude Code](https://code.claude.com) or
[pi](https://pi.dev) 1.4+, or [Codex](https://developers.openai.com/codex/app-server) CLI 0.167+ to run agents.
exo is meant to run on a server box you reach from a laptop or phone over [Tailscale](https://tailscale.com);
everything it shows you, chat pages and each project's preview server alike, has to work from there.
To run it at login and restart it after a crash, through launchd on macOS or a systemd user unit on Linux:
```bash
./setup-service.sh              # also updates it after a rebuild
./setup-service.sh --uninstall
```
Run that from a normal terminal: it records your PATH. Keys exported only in your shell won't reach it.

## Working here

Do related commits in a series in one chat; start a new chat for unrelated work. Checks run after turns; dependencies must be a week old.
Keep folder READMEs to durable purpose, boundaries and rules. Update them when those change.
Feature behavior belongs in the relevant topic document; read only topics needed for the task.
Use the generated file map to locate code instead of maintaining file inventories here.

- [Structure and placement rules](docs/structure.md): read before adding or moving files.
- [Guide](docs/guide.md): usage, configuration and operation.
- [Features](docs/features.md): product overview.
- [What runs where](docs/machines.md): Home, runners, devices and rentals.
- [Deferred work](docs/notes.md): future work.
- [Project commands](docs/commands.md): the mise.toml tasks you, agents and exo run the same way.
- [Preview servers and chat images](docs/preview.md): each project's web interface, ports, tailnet publishing and chat images.
- [Project services](docs/services.md): long-lived processes run from the merged checkout on Home, restarted after merges.

The root command calls orchestration in internal/app; adapters in `agent/` reach it only through `Host`.
Standalone backend mechanisms live in sibling internal packages. Shared settings descriptors live in `fields/`; the Preact UI lives in `web/src/`.
