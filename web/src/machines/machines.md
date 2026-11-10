# Machine diagnostics

Machines lists the local host and Podman even when the runtime is unavailable. Podman is the VM;
its containers appear underneath with chat links when their exo names match a known chat.
Sandbox settings determine the default for new chats; existing chats keep their environments.

While open, the page refreshes every ten seconds without overlapping requests. Backend probes share
a five-second deadline and a five-second cache across viewers. Commands only read state; opening the
page never starts a VM, builds an image or creates a container. Errors include the failed command.

An unreachable environment retains the last successful snapshot until exo restarts and labels it
stale. Partial probe failures display errors and unavailable fields. These are current diagnostics,
not persistent monitoring or a crash history. Container inspect reports the runtime's OOM flag,
exit code and error; CPU and memory come from a single stats sample.

Host memory and CPU come from top on macOS and procfs/top on Linux. Disk is the host root filesystem.
Podman memory includes VM cache, so high usage alone does not establish memory pressure; disk is its
container storage filesystem, and VM limits come from machine list. Missing metrics stay unavailable.
