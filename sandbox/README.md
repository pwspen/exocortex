# sandbox

The image exo builds for chats that run in a container (see `podman.go` and `sandbox.go`). It is
embedded in the binary and tagged by its content hash, so editing it makes new chats build a new image.

Pin every base image by digest and every tool by version, none newer than a week when picked, and
keep checksums for downloads. It holds the toolchains exo's checks know (Go, Python through uv,
TypeScript, Rust) and Claude Code. Per-repo toolchain images come later.
