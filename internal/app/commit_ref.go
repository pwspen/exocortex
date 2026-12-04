package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Only an opaque reference is placed in the worktree admin directory, which is
// also available inside containers. The private database is never mounted there.
func writeChatRef(dir, ref string) error {
	if !publicRef.MatchString(ref) {
		return fmt.Errorf("invalid chat reference")
	}
	path, err := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-path", "exo-chat-ref")
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(ref+"\n"), 0o600)
}

// Runs before Git creates the commit, so signing includes the trailer and
// --no-verify cannot accidentally omit it. Existing references survive replay.
// The same hook refuses a commit by the wrong identity, see commit_identity.go.
func commitMessage(path string) error {
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := refuseMismatch(dir); err != nil {
		return err
	}
	refPath, err := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-path", "exo-chat-ref")
	if err != nil {
		return err
	}
	b, err := os.ReadFile(refPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	ref := strings.TrimSpace(string(b))
	if !publicRef.MatchString(ref) {
		return fmt.Errorf("invalid worktree chat reference")
	}
	message, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if commitChatRef(string(message)) != "" {
		return nil
	}
	// interpret-trailers handles messages containing Git's comment/template lines.
	_, err = git(dir, "interpret-trailers", "--in-place", "--trailer", "Exo-Chat: "+ref, "--", path)
	return err
}

func installCommitRefHook(repo string) error {
	path, err := repoHookPath(repo, "prepare-commit-msg")
	if err != nil {
		return err
	}
	if b, err := os.ReadFile(path); err == nil && !bytes.Contains(b, []byte("Added by exo")) {
		return fmt.Errorf("existing prepare-commit-msg hook at %s; chain exo commit-message to preserve chat references", path)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(fmt.Sprintf("#!/bin/sh\n# Added by exo. Adds an opaque chat reference.\nexec %q commit-message \"$1\"\n", self)), 0o755)
}

func (a *App) linkCommitChats(p Project, commits []Commit) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	byRef, bySHA := map[string]string{}, map[string]string{}
	for id, c := range a.chats {
		if c.Project != p.Slug {
			continue
		}
		if c.Ref != "" {
			byRef[c.Ref] = id
		}
		for _, v := range c.Commits {
			bySHA[v.SHA] = id
		}
	}
	for i := range commits {
		commits[i].Chat = byRef[commitChatRef(commits[i].Body)]
		if commits[i].Chat == "" {
			commits[i].Chat = bySHA[commits[i].SHA]
		}
	}
}

// Install repository hooks in the common Git directory. core.hooksPath may
// belong to the container image or a person's shared configuration.
func repoHookPath(repo, name string) (string, error) {
	common, err := gitLine(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "hooks", name), nil
}
