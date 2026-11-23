package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Caller holds tasks through the durable claim and chat creation. A failed or
// interrupted start retains its identity; retries can never launch another chat.
func (a *App) startWork(w WorkItem, retry bool) (WorkItem, error) {
	if w.Chat != "" {
		if _, exists := a.chat(w.Chat); exists || !retry {
			return w, nil
		}
	}
	if (w.State != "queued" && !(retry && w.State == "active")) || w.Approval == nil || w.Approval.Scope != w.Abstract || w.Approval.Revoked != 0 || w.Approval.Completed != 0 {
		return w, errors.New("approve this exact abstract before starting")
	}
	p, ok := a.project(w.Project)
	if !ok || p.Archived {
		return w, errors.New("choose an active project before starting")
	}
	s, auto, err := a.roleSlot(roleWorker)
	if err != nil {
		return w, err
	}
	images, err := a.approvalImages(Chat{ID: w.ImagesChat, Approval: w.Approval})
	if err != nil {
		return w, err
	}
	if w.Chat == "" {
		w.Chat = newID()
	}
	w.State, w.Updated, w.Note = "active", max(nowMs(), w.Updated+1), ""
	if err := a.saveWork(w); err != nil {
		return w, err
	}
	a.workChanged()
	prompt := "Implement the human-approved abstract below. Keep its scope; propose additional work separately. Commit completed work.\n\n" + w.Abstract
	_, err = a.newChat(w.Project, s, "", Reply{Text: prompt, Images: images, origin: w.SourceChat, authorization: w.Approval},
		chatStart{role: roleWorker, auto: auto, taskID: w.ID, chatID: w.Chat})
	if err != nil {
		w.Note = fmt.Sprintf("Start interrupted: %v. Open the reserved execution chat to continue, or retry preparation if it is missing. The execution identity is retained.", a.chatRedactor(w.SourceChat).Clean(err.Error()))
		if saveErr := a.saveWork(w); saveErr != nil {
			return w, errors.Join(err, saveErr)
		}
		a.workChanged()
	}
	return w, err
}

// An explicit retry may recover preparation that crashed before the chat was
// persisted. Reuse only this reservation's branch and worktree in this repo.
func prepareWorktree(p Project, id string) (string, string, error) {
	branch := "exo/chat/" + id
	dir := filepath.Join(p.Repo, ".exo", "wt", id)
	if _, err := os.Stat(dir); err == nil {
		root, e1 := gitLine(dir, "rev-parse", "--show-toplevel")
		current, e2 := gitLine(dir, "symbolic-ref", "--short", "HEAD")
		common, e3 := gitLine(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
		expected, e4 := gitLine(p.Repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || filepath.Clean(root) != filepath.Clean(dir) || current != branch || common != expected {
			return branch, dir, errors.New("reserved worktree does not match this execution")
		}
		return branch, dir, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return branch, dir, err
	}
	if _, err := git(p.Repo, "show-ref", "--verify", "refs/heads/"+branch); err == nil {
		path, err := reopenWorktree(p, id, branch)
		return branch, path, err
	}
	return createWorktree(p, id, p.Base)
}
