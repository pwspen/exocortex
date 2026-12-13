package app

// How a container reaches exo, which listens on loopback only. Containers
// call host.containers.internal. Podman's macOS VM forwards that name to the
// Mac's loopback, so it just works there. On Linux, rootless Podman gives the
// name an address that reaches the host's LAN address, which a loopback
// listener doesn't answer on: pasta's --map-guest-addr, 169.254.1.2 since
// Podman 5.3, and slirp4netns's gateway both do that. Each backend can also
// map an address to the host's loopback, so exo asks for that mapping and
// names it under host.containers.internal itself. Setup probes the result,
// so a layout this file doesn't know fails with the URL it tried.

import (
	"strconv"
	"strings"
)

// pastaLoopback is the address pasta maps to the host's loopback for exo. It
// sits beside Podman's own 169.254.1.1 (DNS) and 169.254.1.2 (the host's LAN
// address), which stay as they are.
const pastaLoopback = "169.254.1.3"

// hostLoopbackArgs are the `run` flags that make host.containers.internal reach
// exo, given the rootless network command Podman reports and its version.
func hostLoopbackArgs(goos, networkCmd, version string) []string {
	if goos != "linux" {
		return nil
	}
	// Podman 4 doesn't report its rootless network command (the info field came
	// with 5.0, as did pasta as the default), so a 4.x that can't say is using
	// slirp4netns unless containers.conf chose otherwise, and naming it in
	// --network works either way.
	if networkCmd == "" && version != "" && !versionAtLeast(version, 5, 0) {
		networkCmd = "slirp4netns"
	}
	switch networkCmd {
	case "slirp4netns":
		// 10.0.2.2 is slirp4netns's gateway, which allow_host_loopback maps to
		// the host's loopback. Naming it in --add-host stops Podman from adding
		// the LAN address under the same name.
		return []string{"--network", "slirp4netns:allow_host_loopback=true", "--add-host", "host.containers.internal:10.0.2.2"}
	case "pasta":
		// Podman's own pasta flags stay (--map-guest-addr, --dns-forward and
		// --no-map-gw among them); this adds a loopback mapping beside them.
		return []string{"--network", "pasta:--map-host-loopback=" + pastaLoopback, "--add-host", "host.containers.internal:" + pastaLoopback}
	}
	return nil
}

// versionAtLeast reads the leading major.minor of a version like 5.3.1-dev.
func versionAtLeast(v string, major, minor int) bool {
	parts := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".", 3)
	if len(parts) < 2 {
		return false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(strings.TrimFunc(parts[1], func(r rune) bool { return r < '0' || r > '9' }))
	if err1 != nil || err2 != nil {
		return false
	}
	return maj > major || (maj == major && min >= minor)
}

// networkArgs asks Podman once how rootless containers get their network. A
// Podman that can't say gets no flags, and the setup probe reports the result.
func (o *ociSandbox) networkArgs(goos string) []string {
	if goos != "linux" {
		return nil
	}
	o.netOnce.Do(func() {
		o.netCmd, _ = o.run("info", "--format", "{{.Host.RootlessNetworkCmd}}")
		o.netVersion, _ = o.run("version", "--format", "{{.Client.Version}}")
	})
	return hostLoopbackArgs(goos, o.netCmd, o.netVersion)
}
