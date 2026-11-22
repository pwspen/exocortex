package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	decisionUVVersion = "0.11.4"
	decisionUVSHA256  = "9b9cb6c6f58c3246dbf3351ed4e97c500bc3266f5f237d2fd620b66e1c31dc56"
	decisionPython    = "3.13.12"

	flashRepository = "perplexity-ai/pplx-decider-flash-v1.2"
	flashRevision   = "9ff7cf9838e59df461c276b7699d56b244d2af58"
	kevRevision     = "6b719c3c3f367295f6ef336f4f751cf5ff970abc" // kev-1.0
	kevCheckpoint   = "jaredpalmer/kev-4b@6cfce5c2fa4b4bd64026336ab649c5ca78857d52"
	kevBase         = "Qwen/Qwen3.5-4B-Base"
	kevBaseRevision = "1001bb4d826a52d1f399e183466143f4da7b741b"
)

func decisionInstallDir(preset decisionPreset) string {
	return filepath.Join(exoHome(), "tools", "decisions", preset.ID)
}

func decisionEnv(root string) []string {
	var env []string
	for _, item := range os.Environ() {
		name, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(name, "UV_") || strings.HasPrefix(name, "HF_") ||
			strings.HasPrefix(name, "KEV_") || strings.HasPrefix(name, "MLX_DECISION_") ||
			strings.HasPrefix(name, "PYTHON") || name == "VIRTUAL_ENV" || name == "XDG_CACHE_HOME" {
			continue
		}
		env = append(env, item)
	}
	return append(env, "UV_CACHE_DIR="+filepath.Join(root, "uv-cache"),
		"UV_PYTHON_INSTALL_DIR="+filepath.Join(root, "python"),
		"HF_HOME="+filepath.Join(root, "hf"), "HF_HUB_DISABLE_IMPLICIT_TOKEN=1",
		"MLX_DECISION_HOME="+filepath.Join(root, "mlx-decision"), "PYTHONNOUSERSITE=1")
}

func provisionDecision(ctx context.Context, preset decisionPreset, progress func(string)) error {
	root := decisionInstallDir(preset)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	progress("Preparing the pinned Python installer")
	uv, err := installDecisionUV(ctx, filepath.Dir(root))
	if err != nil {
		return fmt.Errorf("install uv: %w", err)
	}
	logPath := filepath.Join(root, "install.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	run := func(dir, program string, args ...string) error {
		cmd := exec.CommandContext(ctx, program, args...)
		cmd.Dir, cmd.Env = dir, decisionEnv(root)
		output := &tailWriter{max: serviceTail}
		cmd.Stdout = io.MultiWriter(logFile, output)
		cmd.Stderr = cmd.Stdout
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w: %s (see %s)", filepath.Base(program), err, output, logPath)
		}
		return nil
	}
	if preset.ID == "kev" {
		return provisionKev(root, uv, progress, run)
	}
	return provisionFlash(root, uv, preset.model, progress, run)
}

type decisionInstallCommand func(dir, program string, args ...string) error

func provisionFlash(root, uv, model string, progress func(string), run decisionInstallCommand) error {
	venv := filepath.Join(root, "venv")
	python := filepath.Join(venv, "bin", "python")
	progress("Installing the MLX Decision runtime")
	if _, err := os.Stat(python); errors.Is(err, os.ErrNotExist) {
		if err := run(root, uv, "--no-config", "venv", "--managed-python", "--python", decisionPython, "--allow-existing", venv); err != nil {
			return err
		}
	}
	requirements := filepath.Join(root, "flash-requirements.txt")
	if err := os.WriteFile(requirements, []byte(flashRequirements), 0o600); err != nil {
		return err
	}
	if err := run(root, uv, "--no-config", "pip", "sync", "--only-binary", ":all:", "--python", python, requirements); err != nil {
		return err
	}
	target := filepath.Join(root, model)
	if _, err := os.Stat(target); err == nil {
		return nil
	}
	staging, err := os.MkdirTemp(root, "flash-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	progress("Downloading the pinned Decider Flash checkpoint")
	raw := filepath.Join(staging, "source")
	if err := run(root, filepath.Join(venv, "bin", "hf"), "download", flashRepository, "--revision", flashRevision,
		"--local-dir", raw, "--include", "*.safetensors", "--include", "*.json", "--include", "*.jinja", "--include", "LICENSE", "--include", "NOTICE"); err != nil {
		return err
	}
	progress("Quantizing Decider Flash to 4-bit MLX")
	converted := filepath.Join(staging, model)
	if err := run(root, filepath.Join(venv, "bin", "mlx-decision"), "convert", "-m", raw, "-o", converted, "--bits", "4", "--group-size", "32"); err != nil {
		return err
	}
	return os.Rename(converted, target)
}

func provisionKev(root, uv string, progress func(string), run decisionInstallCommand) error {
	source := filepath.Join(root, "source")
	progress("Installing the pinned Kev runtime")
	if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
		staging, err := os.MkdirTemp(root, "kev-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		if err := run(staging, "git", "init", "--quiet"); err != nil {
			return err
		}
		if err := run(staging, "git", "fetch", "--depth=1", "https://github.com/jaredpalmer/kev.git", kevRevision); err != nil {
			return err
		}
		if err := run(staging, "git", "checkout", "--quiet", "--detach", kevRevision); err != nil {
			return err
		}
		if err := os.Rename(staging, source); err != nil {
			return err
		}
	}
	if err := run(source, uv, "sync", "--locked", "--no-dev", "--managed-python", "--python", decisionPython, "--extra", "serve"); err != nil {
		return err
	}
	progress("Downloading the pinned Kev checkpoint and base model")
	hf := filepath.Join(source, ".venv", "bin", "hf")
	repo, revision, _ := strings.Cut(kevCheckpoint, "@")
	if err := run(source, hf, "download", repo, "--revision", revision, "--include", "*.json", "--include", "*.safetensors", "--include", "*.pt", "--include", "*.txt", "--include", "*.jinja"); err != nil {
		return err
	}
	return run(source, hf, "download", kevBase, "--revision", kevBaseRevision, "--include", "*.json", "--include", "*.safetensors", "--include", "*.txt", "--include", "*.jinja")
}

func installDecisionUV(ctx context.Context, root string) (string, error) {
	dir := filepath.Join(root, "uv-"+decisionUVVersion)
	path := filepath.Join(dir, "uv")
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	const archive = "uv-aarch64-apple-darwin.tar.gz"
	u := "https://github.com/astral-sh/uv/releases/download/" + decisionUVVersion + "/" + archive
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed with %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return "", err
	}
	if fmt.Sprintf("%x", sha256.Sum256(data)) != decisionUVSHA256 {
		return "", errors.New("download checksum did not match")
	}
	compressed, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return "", errors.New("archive did not contain uv")
		}
		if err != nil {
			return "", err
		}
		if header.Typeflag == tar.TypeReg && header.Name == "uv-aarch64-apple-darwin/uv" {
			break
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(dir, "uv-")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, copyErr := io.Copy(file, reader)
	if err := errors.Join(copyErr, file.Chmod(0o700), file.Close()); err != nil {
		return "", err
	}
	return path, os.Rename(file.Name(), path)
}

// Resolved for arm64 macOS 14+ and Python 3.13 with a 2026-11-15 release cutoff.
const flashRequirements = `annotated-doc==0.0.6
annotated-types==0.8.0
anyio==4.16.0
backports-zstd==1.8.0
certifi==2026.10.23
click==8.5.1
fastapi==0.163.0
filelock==4.2.10
fsspec==2026.9.0
h11==0.16.0
hf-xet==1.8.0
httpcore==1.0.9
httpcore2==2.16.0
httpx==0.28.1
httpx2==2.16.0
huggingface-hub==2.4.0
idna==3.20
markdown-it-py==4.3.0
mdurl==0.1.2
mlx==0.32.4
mlx-decision==1.3.0
mlx-metal==0.32.4
numpy==2.5.4
opentelemetry-api==1.45.2
packaging==26.3
pillow==13.0.0
prompt-toolkit==3.0.53
pydantic==2.14.3
pydantic-core==2.50.4
pygments==2.21.0
pyyaml==6.0.3
rich==15.0.0
shellingham==1.5.4
starlette==1.10.0
tokenizers==0.23.3
tqdm==4.70.1
truststore==0.10.5
typer==0.29.1
typing-extensions==4.16.0
typing-inspection==0.4.5
uvicorn==0.54.0
wcwidth==0.9.4
`
