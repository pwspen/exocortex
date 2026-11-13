package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"exocortex/internal/jsonfile"
)

const logsBranch = "exo/logs" // Legacy only; never created for new repositories.

func legacyLogsDir(repo string) string { return filepath.Join(repo, ".exo", "logs") }

// copyPrivateTree refuses links and special files. Every copied byte is read back
// before migration can remove the source worktree. Existing assets must agree.
func copyPrivateTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("migration refuses nonregular file %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if old, e := os.ReadFile(target); e == nil {
			if !bytes.Equal(old, data) {
				return fmt.Errorf("migration destination differs: %s", target)
			}
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		} else if e = os.WriteFile(target, data, 0o600); e != nil {
			return e
		}
		check, err := os.ReadFile(target)
		if err != nil {
			return err
		}
		if !bytes.Equal(data, check) {
			return fmt.Errorf("migration verification failed: %s", target)
		}
		return nil
	})
}

func (a *App) migrateLogs() error {
	seen := map[string]bool{}
	for _, p := range a.projects {
		if seen[p.Repo] {
			continue
		}
		seen[p.Repo] = true
		if err := a.migrateRepoLogs(p.Repo); err != nil {
			return fmt.Errorf("migrate %s logs: %w", p.Repo, err)
		}
	}
	return nil
}

func (a *App) migrateRepoLogs(repo string) error {
	l := repoLock(repo + "#history-migration")
	l.Lock()
	defer l.Unlock()
	head, branchErr := gitLine(repo, "rev-parse", "--verify", "refs/heads/"+logsBranch)
	dir := legacyLogsDir(repo)
	_, statErr := os.Stat(dir)
	if branchErr != nil && errors.Is(statErr, os.ErrNotExist) {
		return nil
	}
	if branchErr != nil {
		return fmt.Errorf("legacy files exist without their logs branch; leaving them untouched")
	}
	if errors.Is(statErr, os.ErrNotExist) {
		if _, err := git(repo, "worktree", "add", "-q", dir, logsBranch); err != nil {
			return err
		}
	} else if statErr != nil {
		return statErr
	}
	if current, err := gitLine(dir, "symbolic-ref", "--short", "HEAD"); err != nil || current != logsBranch {
		return fmt.Errorf("legacy directory is not the logs worktree")
	}
	root, err := repoRoot(dir)
	if err != nil {
		return err
	}
	if root != repo {
		return fmt.Errorf("legacy worktree belongs to another repository")
	}
	backupRoot := filepath.Join(exoHome(), "history", "recovery", repoHistoryKey(repo))
	if err = os.MkdirAll(backupRoot, 0o700); err != nil {
		return err
	}
	backup, err := os.MkdirTemp(backupRoot, "migration-")
	if err != nil {
		return err
	}
	// The bundle retains all committed revisions; files retain uncommitted state.
	bundle := filepath.Join(backup, "logs.bundle")
	if _, err = git(repo, "bundle", "create", bundle, "refs/heads/"+logsBranch); err != nil {
		return err
	}
	if err = os.Chmod(bundle, 0o600); err != nil {
		return err
	}
	if _, err = git(repo, "bundle", "verify", bundle); err != nil {
		return err
	}
	if err = copyPrivateTree(dir, filepath.Join(backup, "files")); err != nil {
		return err
	}
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*", "*", "chat.json"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		var c Chat
		if err = jsonfile.Read(path, &c); err != nil {
			return err
		}
		if c.ID != filepath.Base(filepath.Dir(path)) || c.Project != filepath.Base(filepath.Dir(filepath.Dir(path))) {
			return fmt.Errorf("chat identity does not match %s", path)
		}
		msgs, err := readLegacyRecords[Msg](filepath.Join(filepath.Dir(path), "messages.jsonl"))
		if errors.Is(err, os.ErrNotExist) {
			msgs, err = nil, nil
		}
		if err != nil {
			return err
		}
		turns, err := readLegacyRecords[Turn](filepath.Join(filepath.Dir(path), "usage.jsonl"))
		if errors.Is(err, os.ErrNotExist) {
			turns, err = nil, nil
		}
		if err != nil {
			return err
		}
		for _, name := range []string{"images", "raw"} {
			src := filepath.Join(filepath.Dir(path), name)
			if _, e := os.Stat(src); errors.Is(e, os.ErrNotExist) {
				continue
			} else if e != nil {
				return e
			}
			if err = copyPrivateTree(src, filepath.Join(chatAssetsDir(c.ID), name)); err != nil {
				return err
			}
		}
		existing, err := db.Resolve(c.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		exists := err == nil
		if exists {
			var saved Chat
			if err = json.Unmarshal(existing, &saved); err != nil {
				return err
			}
			c.Ref = saved.Ref
		}
		if c.Ref == "" {
			c.Ref = newChatRef()
		}
		if !exists {
			if err = a.storeChat(c, msgs, turns); err != nil {
				return err
			}
		}
		want, err := historyRecord(c, msgs, turns)
		if err != nil {
			return err
		}
		got, err := db.Resolve(c.ID)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, want.Chat) {
			return fmt.Errorf("chat verification failed: %s", c.ID)
		}
		for table, records := range map[string][]json.RawMessage{"messages": want.Messages, "usage": want.Usage} {
			actual, e := db.Records(c.ID, table, 0, -1)
			if e != nil {
				return e
			}
			if len(actual) != len(records) {
				return fmt.Errorf("%s count differs for %s", table, c.ID)
			}
			for i, b := range actual {
				if !bytes.Equal(b, records[i]) {
					return fmt.Errorf("%s verification failed for %s", table, c.ID)
				}
			}
		}
	}
	if current, err := gitLine(repo, "rev-parse", "refs/heads/"+logsBranch); err != nil || current != head {
		return fmt.Errorf("logs branch changed during migration")
	}
	if _, err = git(repo, "worktree", "remove", "--force", dir); err != nil {
		return err
	}
	_, err = git(repo, "update-ref", "-d", "refs/heads/"+logsBranch, head)
	return err
}

// Only migration reads the old JSONL files. Missing files stay distinguishable
// from empty files so missing optional ledgers can be handled by migration.
func readLegacyRecords[T any](path string) ([]T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []T
	for line := range bytes.Lines(data) {
		var v T
		if err = json.Unmarshal(line, &v); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, v)
	}
	return out, nil
}

func (a *App) migrateFlowUsage() error {
	db, err := a.historyDB()
	if err != nil {
		return err
	}
	for _, f := range flows {
		imported, e := db.FlowImported(f.ID)
		if e != nil {
			return e
		}
		if imported {
			continue
		}
		turns, e := readLegacyRecords[Turn](filepath.Join(exoHome(), "flows", f.ID, "usage.jsonl"))
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return e
		}
		var records []json.RawMessage
		for _, t := range turns {
			b, e := json.Marshal(t)
			if e != nil {
				return e
			}
			records = append(records, b)
		}
		if e = db.ImportFlow(f.ID, records); e != nil {
			return e
		}
	}
	return nil
}
