package app

// Private attachment storage and redaction. Structured
// chat history lives in SQLite; see history.go.

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"exocortex/internal/redact"
)

func redactChat(c Chat, msgs []Msg, r *redact.Redactor, dir string) (Chat, []Msg, error) {
	c.Asks = nil
	if msgs != nil {
		msgs = append([]Msg{}, msgs...)
	}
	for i, m := range msgs {
		if m.Role == "assistant" {
			msgs[i].Text = captureMessageImages(c, dir, m.Text)
		}
	}
	// Redact string values before encoding, including approval scopes, context,
	// proposals and tool payloads. Keep numbers exact and JSON structure intact.
	snapshot := struct {
		Chat     Chat
		Messages []Msg
	}{c, msgs}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return c, nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value any
	if err = dec.Decode(&value); err != nil {
		return c, nil, err
	}
	data, err = json.Marshal(redactStrings(value, r))
	if err != nil {
		return c, nil, err
	}
	// Decode into fresh storage: reusing the shallow snapshot would mutate
	// shared approval pointers and message slices while other readers use them.
	var cleaned struct {
		Chat     Chat
		Messages []Msg
	}
	if err = json.Unmarshal(data, &cleaned); err != nil {
		return c, nil, err
	}
	return cleaned.Chat, cleaned.Messages, nil
}

func redactStrings(v any, r *redact.Redactor) any {
	switch x := v.(type) {
	case string:
		return r.Clean(x)
	case []any:
		for i, val := range x {
			x[i] = redactStrings(val, r)
		}
	case map[string]any:
		for k, val := range x {
			x[k] = redactStrings(val, r)
		}
	}
	return v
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
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	return name, os.WriteFile(path, data, 0o600)
}

// cleanRaw redacts an agent transcript and moves embedded images out of it.
// Transcripts may be JSONL or a single JSON document.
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

func (a *App) chatRedactor(id string) *redact.Redactor {
	c, _ := a.chat(id)
	p, _ := a.project(c.Project)
	return a.redactor(p, c.Worktree)
}
