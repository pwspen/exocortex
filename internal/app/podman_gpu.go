package app

// NVIDIA GPUs reach containers through the Container Device Interface: the
// NVIDIA Container Toolkit writes a spec naming the device nodes and driver
// libraries to inject, and rootless Podman reads it from /etc/cdi or
// /var/run/cdi. Every container gets every GPU once the spec exists, since the
// machine is the person's own; the toolkit's service regenerates the spec when
// the driver changes. The image carries the GL and EGL loaders, so headless
// rendering works once the driver is injected.

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
)

var (
	cdiSpecDirs    = []string{"/etc/cdi", "/var/run/cdi"}
	nvidiaDriverAt = "/proc/driver/nvidia/version"
)

// cdiGPUArgs are the `run` flags that hand containers the GPUs, when a CDI
// spec in one of dirs describes them.
func cdiGPUArgs(goos string, dirs []string) []string {
	if goos != "linux" || !hasGPUSpec(dirs) {
		return nil
	}
	return []string{"--device", "nvidia.com/gpu=all"}
}

// hasGPUSpec reports whether a spec under dirs names nvidia.com/gpu devices.
func hasGPUSpec(dirs []string) bool {
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ext := filepath.Ext(e.Name()); ext != ".yaml" && ext != ".yml" && ext != ".json" {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(dir, e.Name())); err == nil && bytes.Contains(b, []byte("nvidia.com/gpu")) {
				return true
			}
		}
	}
	return false
}

// gpuNote is what the Machines page says about the GPU: nothing on a machine
// without an NVIDIA driver, how to share it when the spec is missing.
func gpuNote(goos string, dirs []string, driverAt string) string {
	if goos != "linux" {
		return ""
	}
	if _, err := os.Stat(driverAt); err != nil {
		return ""
	}
	if hasGPUSpec(dirs) {
		return " Containers get the NVIDIA GPU."
	}
	return " The NVIDIA GPU isn't shared with containers yet: install the NVIDIA Container Toolkit, then run" +
		" sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml once."
}

func (o *ociSandbox) gpuArgs() []string { return cdiGPUArgs(runtime.GOOS, cdiSpecDirs) }
