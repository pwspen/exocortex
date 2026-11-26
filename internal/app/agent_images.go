package app

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var markdownImage = regexp.MustCompile(`!\[[^\]\n]*\]\( *(<[^>\n]+>|[^\s)]+)(?: +"[^"\n]*")? *\)`)

func captureMessageImages(c Chat, dir, text string) string {
	return markdownImage.ReplaceAllStringFunc(text, func(markdown string) string {
		match := markdownImage.FindStringSubmatch(markdown)
		source := strings.Trim(match[1], "<>")
		if strings.HasPrefix(source, "/api/") {
			return markdown
		}
		name, err := captureImage(c.Worktree, dir, source)
		if err != nil {
			return markdown
		}
		return strings.Replace(markdown, match[1], "/api/chats/"+c.ID+"/images/"+name, 1)
	})
}

// captureImage confines reads, including symlinks, to the chat worktree.
func captureImage(worktree, dir, source string) (string, error) {
	u, err := url.Parse(source)
	if err != nil || (u.Scheme != "" && u.Scheme != "file") || u.Host != "" || worktree == "" {
		return "", fmt.Errorf("not a worktree image")
	}
	path := u.Path
	if filepath.IsAbs(path) {
		path, err = filepath.Rel(worktree, path)
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsLocal(path) {
		return "", fmt.Errorf("image outside worktree")
	}
	root, err := os.OpenRoot(worktree)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 20<<20 {
		return "", fmt.Errorf("unsupported image file")
	}
	data, err := io.ReadAll(io.LimitReader(f, (20<<20)+1))
	if err != nil || len(data) > 20<<20 {
		return "", fmt.Errorf("cannot read image")
	}
	if isPlotPath(path) {
		return savePlot(dir, data)
	}
	return saveImage(dir, Image{Mime: http.DetectContentType(data), Data: base64.StdEncoding.EncodeToString(data)})
}
