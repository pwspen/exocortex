package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type workLaunch struct {
	slot   Slot
	auto   bool
	images []Image
}

func (a *App) pinnedSlot(w WorkItem) (Slot, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return namedSlot(a.cfg.Roster, w.Slot)
}

// Claim the reservation under tasks. Chat creation runs after releasing it
// because project sync can also update the queue.
func (a *App) claimWork(e taskEdit) (WorkItem, *workLaunch, error) {
	a.tasks.Lock()
	defer a.tasks.Unlock()
	w, err := a.workForEdit(e.ID, e.Updated)
	if err != nil {
		return w, nil, err
	}
	if a.startingWork[w.ID] {
		return w, nil, errors.New("this work is already starting")
	}
	retry := e.Action == "retry-start"
	if w.Chat != "" {
		if _, exists := a.chat(w.Chat); exists || !retry {
			return w, nil, nil
		}
	}
	if (w.State != "queued" && !(retry && w.State == "active")) || !w.approvedScope() {
		return w, nil, errors.New("approve this exact abstract before starting")
	}
	// A note typed with Start is the person's own words, so it re-approves the
	// abstract it extends in the same step.
	if !retry {
		if noted, err := a.addNote(&w, e.Note); err != nil {
			return w, nil, err
		} else if noted {
			prior := *w.Approval
			w.ApprovalHistory = append(w.ApprovalHistory, prior)
			w.Approval = approval(prior.Source, w.Abstract)
			w.Approval.Images = append([]string(nil), prior.Images...)
		}
	}
	p, ok := a.project(w.Project)
	if !ok || p.Archived {
		return w, nil, errors.New("choose an active project before starting")
	}
	var s Slot
	var auto bool
	if e.dispatchSlot != nil {
		s = *e.dispatchSlot
	} else if pinned, ok := a.pinnedSlot(w); ok {
		s = pinned
	} else {
		s, auto, err = a.roleSlot(roleWorker)
	}
	if err != nil {
		return w, nil, err
	}
	images, err := a.approvalImages(Chat{ID: w.ImagesChat, Approval: w.Approval})
	if err != nil {
		return w, nil, err
	}
	if w.Chat == "" {
		w.Chat = newID()
	}
	w.State, w.Updated, w.Note = "active", max(nowMs(), w.Updated+1), ""
	if err := a.saveWork(w); err != nil {
		return w, nil, err
	}
	if a.startingWork == nil {
		a.startingWork = make(map[string]bool)
	}
	a.startingWork[w.ID] = true
	a.workChanged()
	return w, &workLaunch{slot: s, auto: auto, images: images}, nil
}

func (a *App) startWork(e taskEdit) (WorkItem, error) {
	w, launch, err := a.claimWork(e)
	if launch == nil {
		return w, err
	}
	prompt := "Implement the human-approved abstract below. Keep its scope; propose additional work separately. Commit completed work.\n\n" + w.Abstract
	_, err = a.newChat(w.Project, launch.slot, "", Reply{dispatch: e.dispatchSlot != nil, Text: prompt, Images: launch.images, origin: w.SourceChat, authorization: w.Approval},
		chatStart{role: roleWorker, auto: launch.auto, taskID: w.ID, chatID: w.Chat})

	a.tasks.Lock()
	defer a.tasks.Unlock()
	delete(a.startingWork, w.ID)
	defer a.workChanged()
	if err == nil {
		return w, nil
	}
	// Completion may have advanced the item during dispatch.
	if _, versionErr := a.workForEdit(w.ID, w.Updated); versionErr == nil {
		w.Note = fmt.Sprintf("Start interrupted: %v. Open the reserved execution chat to continue, or retry preparation if it is missing. The execution identity is retained.", a.chatRedactor(w.SourceChat).Clean(err.Error()))
		if saveErr := a.saveWork(w); saveErr != nil {
			return w, errors.Join(err, saveErr)
		}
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
