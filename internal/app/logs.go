package app

// The exo/logs branch is checked out at <repo>/.exo/logs, so transcripts are
// plain files agents can grep, but never touch main, diffs or LOC:
//
//	.exo/logs/<project>/<chat>/chat.json       metadata; enough to rebuild the list
//	.exo/logs/<project>/<chat>/messages.jsonl  normalized, for every agent alike
//	.exo/logs/<project>/<chat>/usage.jsonl     tokens and cost, one line per turn and model
//	.exo/logs/<project>/<chat>/images/       attachments, by content hash
//	.exo/logs/<project>/<chat>/raw/            the agent's own transcript, for resume
//
// Everything passes through the redact.Redactor. Images can't be scanned for secrets.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"exocortex/internal/jsonfile"
	"exocortex/internal/redact"
)

const logsBranch = "exo/logs"

func logsDir(repo string) string { return filepath.Join(repo, ".exo", "logs") }

func chatLogDir(p Project, id string) string { return filepath.Join(logsDir(p.Repo), p.Slug, id) }

func ensureLogs(repo string) error {
	dir := logsDir(repo)
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return nil
	}
	if _, err := git(repo, "rev-parse", "--verify", "refs/heads/"+logsBranch); err != nil {
		// An orphan branch with one empty commit, made without touching any checkout.
		tree, err := gitLine(repo, "hash-object", "-t", "tree", "/dev/null")
		if err != nil {
			return err
		}
		sha, err := gitLine(repo, "-c", "user.name=exo", "-c", "user.email=exo@localhost", "commit-tree", tree, "-m", "exo logs")
		if err != nil {
			return err
		}
		if _, err := git(repo, "update-ref", "refs/heads/"+logsBranch, sha); err != nil {
			return err
		}
	}
	_, _ = git(repo, "worktree", "prune")
	_, err := git(repo, "worktree", "add", "-q", dir, logsBranch)
	return err
}

func commitLogs(repo, msg string) error {
	l := repoLock(repo + "#logs")
	l.Lock()
	defer l.Unlock()
	dir := logsDir(repo)
	if !dirty(dir) {
		return nil
	}
	if _, err := git(dir, "add", "-A"); err != nil {
		return err
	}
	_, err := git(dir, "-c", "user.name=exo", "-c", "user.email=exo@localhost", "commit", "-q", "--no-verify", "-m", msg)
	return err
}

// writeChat replaces a chat's log files. Fields are redacted one at a time,
// never the encoded JSON, because a pattern could swallow an escaped quote.
func writeChat(p Project, c Chat, msgs []Msg, r *redact.Redactor) error {
	dir := chatLogDir(p, c.ID)
	c.Title, c.Short, c.Error = r.Clean(c.Title), r.Clean(c.Short), r.Clean(c.Error)
	c.Asks = nil
	if c.Checks != nil {
		chk := *c.Checks
		chk.Steps = append([]CheckStep(nil), chk.Steps...)
		for i := range chk.Steps {
			chk.Steps[i].Output = r.Clean(chk.Steps[i].Output)
		}
		c.Checks = &chk
	}
	if err := jsonfile.Write(filepath.Join(dir, "chat.json"), c); err != nil {
		return err
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	for _, m := range msgs {
		if m.Role == "assistant" {
			m.Text = captureMessageImages(c, dir, m.Text)
		}
		m.Text = r.Clean(m.Text)
		m.Tools = append([]Tool(nil), m.Tools...)
		for i := range m.Tools {
			m.Tools[i].Input = r.Clean(m.Tools[i].Input)
			m.Tools[i].Output = r.Clean(m.Tools[i].Output)
		}
		if err := enc.Encode(m); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(dir, "messages.jsonl"), b.Bytes(), 0o644)
}

func readMessages(dir string) ([]Msg, error) {
	b, err := os.ReadFile(filepath.Join(dir, "messages.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Msg
	for line := range bytes.Lines(b) {
		var m Msg
		if err := json.Unmarshal(line, &m); err != nil {
			return out, err
		}
		out = append(out, m)
	}
	return out, nil
}

// saveImage stores an attachment by content hash and returns its file name.
func saveImage(dir string, img Image) (string, error) {
	data, err := base64.StdEncoding.DecodeString(img.Data)
	if err != nil {
		return "", fmt.Errorf("image is not base64: %w", err)
	}
	ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}[img.Mime]
	if ext == "" {
		return "", fmt.Errorf("unsupported image type %q", img.Mime)
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:8]) + ext
	path := filepath.Join(dir, "images", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	return name, os.WriteFile(path, data, 0o644)
}

// cleanRaw redacts an agent transcript and moves embedded images out of it.
// Claude Code transcripts are JSONL; OpenCode's export is one JSON document.
// Either way the result stays parseable, which is what resume needs.
func cleanRaw(data []byte, dir string, r *redact.Redactor) []byte {
	var out bytes.Buffer
	for line := range bytes.Lines(data) {
		var v any
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		if dec.Decode(&v) != nil {
			out.WriteString(r.Clean(string(line)))
			continue
		}
		enc := json.NewEncoder(&out)
		enc.SetEscapeHTML(false)
		if enc.Encode(walkRaw(v, dir, r)) != nil {
			continue
		}
	}
	return out.Bytes()
}

func walkRaw(v any, dir string, r *redact.Redactor) any {
	switch t := v.(type) {
	case string:
		return r.Clean(t)
	case []any:
		for i := range t {
			t[i] = walkRaw(t[i], dir, r)
		}
		return t

	case map[string]any:
		// Codex uses image/input_image URLs; MCP results use inline data.
		for _, key := range []string{"url", "image_url", "imageUrl"} {
			if value, ok := t[key].(string); ok && strings.HasPrefix(value, "data:image/") {
				parts := strings.SplitN(strings.TrimPrefix(value, "data:"), ";base64,", 2)
				if len(parts) == 2 {
					if name, err := saveImage(dir, Image{Mime: parts[0], Data: parts[1]}); err == nil {
						t[key] = "[image: images/" + name + "]"
					} else {
						t[key] = "[image omitted]"
					}
				}
			}
		}
		if t["type"] == "image" {
			if data, ok := t["data"].(string); ok {
				mime, _ := t["mimeType"].(string)
				if name, err := saveImage(dir, Image{Mime: mime, Data: data}); err == nil {
					return map[string]any{"type": "text", "text": "[image: images/" + name + "]"}
				}
				return map[string]any{"type": "text", "text": "[image omitted]"}
			}
		}
		if t["type"] == "image" {
			if src, ok := t["source"].(map[string]any); ok {
				data, _ := src["data"].(string)
				mime, _ := src["media_type"].(string)
				if name, err := saveImage(dir, Image{Mime: mime, Data: data}); err == nil {
					return map[string]any{"type": "text", "text": "[image: images/" + name + "]"}
				}
			}
		}
		for k, val := range t {
			t[k] = walkRaw(val, dir, r)
		}
		return t
	}
	return v
}
