package app

// How a container reaches exo, which listens on loopback only. Containers
// call host.containers.internal. Podman's macOS VM forwards that name to the
// Mac's loopback, so it just works there. On Linux, rootless Podman gives the
// name the host's LAN address, which a loopback listener doesn't answer on,
// unless the network backend maps it: Podman 5.3 and newer with pasta point
// it at an address pasta maps to loopback, and slirp4netns can be told to
// allow the host loopback at its gateway address. Setup probes the result,
// so a layout this file doesn't know fails with the URL it tried.

import (
	"fmt"
	"strconv"
	"strings"
)

// hostLoopbackArgs are the `run` flags that make host.containers.internal reach
// exo, given the rootless network command Podman reports and its version.
func hostLoopbackArgs(goos, networkCmd, version string) ([]string, error) {
	if goos != "linux" {
		return nil, nil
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
		return []string{"--network", "slirp4netns:allow_host_loopback=true", "--add-host", "host.containers.internal:10.0.2.2"}, nil
	case "pasta":
		if versionAtLeast(version, 5, 3) {
			return nil, nil
		}
		return nil, fmt.Errorf("Podman %s with pasta gives containers no way to reach exo on this machine; "+
			"upgrade to Podman 5.3 or newer, or set rootless_network_cmd = \"slirp4netns\" under [network] in ~/.config/containers/containers.conf", version)
	}
	return nil, nil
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
func (o *ociSandbox) networkArgs(goos string) ([]string, error) {
	if goos != "linux" {
		return nil, nil
	}
	o.netOnce.Do(func() {
		o.netCmd, _ = o.run("info", "--format", "{{.Host.RootlessNetworkCmd}}")
		o.netVersion, _ = o.run("version", "--format", "{{.Client.Version}}")
	})
	return hostLoopbackArgs(goos, o.netCmd, o.netVersion)
}
