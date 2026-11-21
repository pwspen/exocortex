package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"exocortex/internal/jsonfile"
)

const skyVersion = "0.14.2"
const skyCutoff = "2026-10-28T18:23:00Z"
const skyConfig = "allowed_clouds: [runpod]\n"

// SkyPilot normally trusts every loopback caller. Require a private token
// before local callers can reach the API that holds the RunPod credentials.
const skyAuthPlugin = `
import hmac
import os
from starlette.responses import PlainTextResponse
from sky.clouds.runpod import RunPod
from sky.server.plugins import BasePlugin, PluginContext

class ExoAuth(BasePlugin):
    def install(self, ctx):
        # 0.14.2 has no RunPod remote_identity configuration. Retain the key
        # for provider calls and suppress its file mount in every worker.
        RunPod.get_credential_file_mounts = lambda _: {}
        if ctx.context != PluginContext.UVICORN:
            return

        expected = ("Bearer " + os.environ["SKYPILOT_SERVER_EXO_TOKEN"]).encode()

        class Authorize:
            def __init__(self, app):
                self.app = app

            async def __call__(self, scope, receive, send):
                if scope["type"] == "websocket":
                    await send({"type": "websocket.close", "code": 1008})
                    return
                if scope["type"] != "http":
                    await self.app(scope, receive, send)
                    return
                headers = scope["headers"]
                if scope["path"] != "/api/health" and not hmac.compare_digest(dict(headers).get(b"authorization", b""), expected):
                    await PlainTextResponse("exo authorization required", status_code=401)(scope, receive, send)
                    return
                if scope["path"] == "/exo-health":
                    await PlainTextResponse("exo")(scope, receive, send)
                    return
                scope["headers"] = [(key, value) for key, value in headers if key != b"authorization"]
                await self.app(scope, receive, send)

        ctx.app.add_middleware(Authorize)
`

type skyEndpoint struct {
	Port  string
	Token string
}

var skySetup sync.Mutex

func skyHome() string { return filepath.Join(exoHome(), "sky") }

func skyEnv() []string {
	home := skyHome()
	return []string{"HOME=" + home, "SKY_RUNTIME_DIR=" + home, "PATH=" + os.Getenv("PATH"),
		"PYTHONUTF8=1", "PYTHONPATH=" + home, "SKYPILOT_DISABLE_USAGE_COLLECTION=1", "TERM=dumb"}
}

func (e skyEndpoint) env() []string {
	return append(skyEnv(), "SKYPILOT_API_SERVER_LOCAL_PORT="+e.Port,
		"SKYPILOT_SERVER_EXO_TOKEN="+e.Token, "SKYPILOT_SERVICE_ACCOUNT_TOKEN="+e.Token)
}

func (e skyEndpoint) probe() (bool, error) {
	req, err := http.NewRequest("GET", "http://127.0.0.1:"+e.Port+"/exo-health", nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+e.Token)
	client := http.Client{
		Timeout:       2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if errors.Is(err, syscall.ECONNREFUSED) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16))
	if err != nil || resp.StatusCode != http.StatusOK || string(body) != "exo" {
		return false, fmt.Errorf("port %s did not answer as exo's private SkyPilot server", e.Port)
	}
	return true, nil
}

func skyExec(timeout time.Duration, env []string, bin string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir, cmd.Env = skyHome(), env
	var stderr limitedBuffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		detail := string(out) + stderr.String()
		for _, kv := range env {
			if token, ok := strings.CutPrefix(kv, "SKYPILOT_SERVICE_ACCOUNT_TOKEN="); ok {
				detail = strings.ReplaceAll(detail, token, "[redacted]")
			}
		}
		return nil, fmt.Errorf("%s %s: %w: %s", filepath.Base(bin), args[0], err, tail(detail, serviceTail))
	}
	return out, nil
}

// skyFile changes only exo-owned files. Rename also makes permission changes
// atomic when a credential was previously written with a different mode.
func skyFile(path string, data []byte, mode os.FileMode) error {
	if b, err := os.ReadFile(path); err == nil && bytes.Equal(b, data) {
		return os.Chmod(path, mode)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".exo-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func skyInstall(bin string) error {
	if _, err := os.Stat(bin); err == nil {
		return nil
	}
	uv, err := exec.LookPath("uv")
	if err != nil {
		uv, err = installSkyUV()
		if err != nil {
			return err
		}
	}
	dir := filepath.Dir(filepath.Dir(bin))
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	env := skyEnv()
	if _, err := skyExec(5*time.Minute, env, uv, "venv", "--allow-existing", "--python", "3.11", dir); err != nil {
		return err
	}
	_, err = skyExec(5*time.Minute, env, uv, "pip", "install", "--python", filepath.Join(dir, "bin", "python"),
		"--exclude-newer", skyCutoff, "skypilot[runpod]=="+skyVersion)
	return err
}

func installSkyUV() (string, error) {
	const version = "0.11.4"
	type asset struct{ target, sha string }
	assets := map[string]asset{
		"darwin/arm64": {"aarch64-apple-darwin", "9b9cb6c6f58c3246dbf3351ed4e97c500bc3266f5f237d2fd620b66e1c31dc56"},
		"darwin/amd64": {"x86_64-apple-darwin", "c326edaf3fd492f53d1c58777f3459c0d87bf9dae8d89e80aec4b0da6622dcf3"},
		"linux/arm64":  {"aarch64-unknown-linux-gnu", "f5aa91bba0b98d85a4e5262e2847f9ab2273c754f6374dff62b37ef18c65a2e7"},
		"linux/amd64":  {"x86_64-unknown-linux-gnu", "12f9a192bb32d70470aa22cbd2a193d1323a3f58f6ac5f9e3866aaca760c98c6"},
	}
	a, ok := assets[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", errors.New("install uv to use SkyPilot on this platform")
	}
	path := filepath.Join(toolsDir(), "uv", version, "uv")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	client := http.Client{Timeout: 2 * time.Minute}
	prefix := "uv-" + a.target
	resp, err := client.Get("https://github.com/astral-sh/uv/releases/download/" + version + "/" + prefix + ".tar.gz")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download uv: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != a.sha {
		return "", errors.New("downloaded uv did not match its pinned checksum")
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return "", err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err != nil {
			return "", fmt.Errorf("find uv in its archive: %w", err)
		}
		if h.Name == prefix+"/uv" {
			data, err := io.ReadAll(tr)
			if err != nil {
				return "", err
			}
			return path, skyFile(path, data, 0o700)
		}
	}
}

func prepareSky(key, bin string, shutdown bool) (skyEndpoint, error) {
	skySetup.Lock()
	defer skySetup.Unlock()
	home := skyHome()
	path := filepath.Join(home, "endpoint.json")
	var e skyEndpoint
	if err := jsonfile.Read(path, &e); errors.Is(err, os.ErrNotExist) {
		if shutdown {
			return e, nil
		}
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return e, err
		}
		e = skyEndpoint{Port: strconv.Itoa(l.Addr().(*net.TCPAddr).Port), Token: "sky_" + rand.Text()}
		_ = l.Close()
		if err := jsonfile.Write(path, e); err != nil {
			return e, err
		}
	} else if err != nil {
		return e, err
	}
	if shutdown {
		ok, err := e.probe()
		if ok {
			_, err = skyExec(30*time.Second, e.env(), bin, "api", "stop")
		}
		return e, err
	}
	for name, content := range map[string]string{
		".sky/config.yaml":    skyConfig,
		".sky/plugins.yaml":   "plugins:\n  - class: exo_sky_auth.ExoAuth\n",
		"exo_sky_auth.py":     skyAuthPlugin,
		".runpod/config.toml": "[default]\napi_key = " + strconv.Quote(key) + "\n",
	} {
		if err := skyFile(filepath.Join(home, name), []byte(content), 0o600); err != nil {
			return e, err
		}
	}
	ok, err := e.probe()
	if ok || err != nil {
		return e, err
	}
	if _, err := skyExec(90*time.Second, e.env(), bin, "api", "start"); err != nil {
		return e, err
	}
	if ok, err := e.probe(); !ok {
		return e, fmt.Errorf("SkyPilot's private API did not start: %v", err)
	}
	return e, nil
}

func skyCommand(key string, timeout time.Duration, args ...string) ([]byte, error) {
	bin := filepath.Join(toolsDir(), "skypilot", skyVersion, "bin", "sky")
	if args[0] == "shutdown" {
		_, err := prepareSky(key, bin, true)
		return nil, err
	}
	skySetup.Lock()
	err := os.MkdirAll(skyHome(), 0o700)
	if err == nil {
		err = skyInstall(bin)
	}
	skySetup.Unlock()
	if err != nil {
		return nil, err
	}
	if args[0] == "catalog" {
		python := filepath.Join(filepath.Dir(bin), "python")
		return skyExec(timeout, skyEnv(), python, "-c", skyCatalog)
	}
	e, err := prepareSky(key, bin, false)
	if err != nil {
		return nil, err
	}
	return skyExec(timeout, e.env(), bin, args...)
}

const skyCatalog = `
import ast
import json
from sky.catalog.runpod_catalog import _df

offers = {}
for row in _df.itertuples(index=False):
    if not isinstance(row.AcceleratorName, str) or not (0 < row.Price < float("inf")):
        continue
    offer = offers.get(row.InstanceType)
    if offer and offer["rate"] <= row.Price:
        continue
    gpu = ast.literal_eval(row.GpuInfo)
    offers[row.InstanceType] = dict(instance=row.InstanceType, gpu=row.AcceleratorName,
        vram=gpu["TotalGpuMemoryInMiB"] // int(row.AcceleratorCount),
        count=int(row.AcceleratorCount), rate=row.Price)
print(json.dumps(list(offers.values())))
`

// Sky's first command may print startup messages before a JSON result.
func skyJSON(out []byte, to any) error {
	for line := out; len(line) > 0; {
		data := bytes.TrimSpace(line)
		if len(data) > 0 && data[0] == '[' && json.Valid(data) {
			return json.Unmarshal(data, to)
		}
		_, line, _ = bytes.Cut(line, []byte("\n"))
	}
	return fmt.Errorf("SkyPilot did not return JSON: %s", strings.TrimSpace(tail(string(out), serviceTail)))
}
