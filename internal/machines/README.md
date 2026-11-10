# machines

Read-only host and Podman diagnostics with bounded commands. Callers supply the Podman binary
and command runner; this package never reads application settings or changes environments.
Tests use fixture output and fake runners, never a real container runtime.
