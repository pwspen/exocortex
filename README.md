# exo
A local website for running coding agents across your repos, with one queue for what needs you.
Keep each chat to one line of work: a series of related commits reuses its cached context, while
unrelated context makes agents worse and costlier, so starting (**+** per project, or **⌥1–9**),
closing and reopening chats are all one step.
```bash
make                  # builds the UI and the Go binary
./exo add ~/projects/my-repo
./exo serve           # http://127.0.0.1:7777; ./exo open signs a browser in
```
You need Go and Node to build, and [Claude Code](https://code.claude.com) or
[pi](https://pi.dev) 1.4+, or [Codex](https://developers.openai.com/codex/app-server) CLI 0.167+ to run agents. Checks use `uv` for Python and `rustup` for Rust.
To run it at login and restart it after a crash, through launchd on macOS or a systemd user unit on Linux:
```bash
./setup-service.sh              # also updates it after a rebuild
./setup-service.sh --uninstall
```
Run that from a normal terminal: it records your PATH. Keys exported only in your shell won't reach it.

## Working here

Do related commits in a series in one chat; start a new chat for unrelated work.
Checks run after turns; dependencies must be a week old.
Keep folder READMEs to durable purpose, boundaries and rules. Update them when those change.
Feature behavior belongs in the relevant topic document; read only topics needed for the task.
Use the generated file map to locate code instead of maintaining file inventories here.

- [Structure and placement rules](docs/structure.md): read before adding or moving files.
- [Guide](docs/guide.md): usage, configuration and operation.
- [Features](docs/features.md): product overview.
- [Deferred work](docs/notes.md): future work.
- [Preview and image handling](docs/preview.md): headless checks and chat images.

The root command calls orchestration in internal/app; adapters in `agent/` reach it only through `Host`.
Standalone backend mechanisms live in sibling internal packages. Shared settings descriptors live in `fields/`; the Preact UI lives in `web/src/`.
