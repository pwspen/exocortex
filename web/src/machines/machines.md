# Machine diagnostics

Machines is a section of Overview, drawn as nested boxes: the host holds the Podman VM, which holds
one tile per container. Where Podman runs natively (Linux without a Podman machine), containers sit
directly in the host box. Every box shows CPU and memory; host and VM add disk, and VM sizes appear as
chips. Container tiles link to their chat when the exo name matches a known chat, and lead with
uptime. Stopped containers fold under a count that calls out any out-of-memory kills. The host and
Podman always appear, even when the runtime is unavailable. Sandbox settings determine the default
for new chats, marked on its box; existing chats keep their environments.

While Overview is open, the section refreshes every ten seconds without overlapping requests. Backend probes share
a five-second deadline and a five-second cache across viewers. Commands only read state; opening the
page never starts a VM, builds an image or creates a container. Errors include the failed command.

An unreachable environment retains the last successful snapshot until exo restarts and labels it
stale. Partial probe failures display errors and unavailable fields. These are current diagnostics,
not persistent monitoring or a crash history. Container inspect reports the runtime's OOM flag,
exit code and error; CPU and memory come from a single stats sample, and
uptime from the container's start time.

Host memory and CPU come from top on macOS and procfs/top on Linux. Disk is the host root filesystem.
Podman memory includes VM cache, so high usage alone does not establish memory pressure; disk is its
container storage filesystem, and VM limits come from machine list. Missing metrics stay unavailable.
