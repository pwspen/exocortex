# sandbox

The image exo builds for chats that run in a container (see `internal/app/podman.go` and `internal/app/sandbox.go`). It is
embedded in the binary and tagged by its content hash, so editing it makes new chats build a new image.

Pin every base image by digest and every tool by version, none newer than a week when picked, and
keep checksums for downloads. It holds the toolchains exo's checks know (Go, Python through uv,
TypeScript, Rust), mise for project commands, Claude Code, Codex and pi (1.4.0, published 2026-10-21).
It also holds the GL and EGL loaders, so headless rendering works once `internal/app/podman_gpu.go`
injects the NVIDIA driver. Per-repo toolchain images come later.
Toolchains must stay on PATH in login shells too, since agents such as Codex run commands with `bash -lc`.

Exception: Codex is pinned at 0.167.0, published 2026-11-06, a day before it was picked, because exo's
app-server protocol needs 0.167 or newer. Move it only to a release at least a week old.
