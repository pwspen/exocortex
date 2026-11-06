package main

import (
	"strconv"
	"strings"
)

// Lane is a stretch of work beside the base, drawn under the LOC chart. From
// and To index the LOC series, so the two line up. exo rebases chats and
// fast-forwards the base, which leaves it nearly linear: most lanes are chats.
type Lane struct {
	Chat   string `json:"chat,omitempty"`
	Name   string `json:"name"`
	Status string `json:"status"`
	From   int    `json:"from"`
	// To is the commit the lane landed at, or -1 while it is still open.
	To int `json:"to"`
	// Commits index what the lane put on the base.
	Commits []int `json:"commits,omitempty"`
	// Count is how many commits the lane made, landed or not.
	Count int   `json:"count"`
	Start int64 `json:"start"`
	End   int64 `json:"end,omitempty"`
}

// lanes builds one lane per chat with commits, and one per merge on the base
// that no chat accounts for. A merged chat's fork point is guessed from when it
// started, since the rebase rewrote where it really left the base.
func lanes(p Project, series []LOCPoint, chats []Chat) []Lane {
	idx := map[string]int{}
	for i, pt := range series {
		idx[pt.Commit] = i
	}
	at := func(ms int64) int {
		i := 0
		for j, pt := range series {
			if pt.Time <= ms {
				i = j
			}
		}
		return i
	}
	out := []Lane{}
	owned := map[string]bool{}
	for _, c := range chats {
		l := Lane{Chat: c.ID, Name: chatName(c), Status: c.Status, To: -1, Count: len(c.Commits), Start: c.Created}
		for _, cm := range c.Commits {
			owned[cm.SHA] = true
		}
		switch {
		case c.Status == StatusMerged:
			to, ok := idx[c.Commit]
			if !ok {
				continue
			}
			l.To, l.From, l.End = to, at(c.Created), c.Updated
			for _, cm := range c.Commits {
				if i, ok := idx[cm.SHA]; ok {
					l.Commits = append(l.Commits, i)
					l.From = min(l.From, i-1)
				}
			}
			l.From = max(0, min(l.From, to-1))
		case c.Status == StatusClosed:
			if len(c.Commits) == 0 {
				continue
			}
			l.From, l.End = at(c.Created), c.Updated
			l.To = max(l.From, at(c.Updated))
		case c.open():
			l.From = at(c.Created)
			if mb, err := gitLine(p.Repo, "merge-base", p.Base, c.Branch); err == nil {
				if i, ok := idx[mb]; ok {
					l.From = i
				}
			}
			if n, err := gitLine(p.Repo, "rev-list", "--count", p.Base+".."+c.Branch); err == nil {
				l.Count, _ = strconv.Atoi(n)
			}
		default:
			continue
		}
		out = append(out, l)
	}
	merges, err := git(p.Repo, "log", "--first-parent", "--merges", "--format=%H%x1f%P%x1f%ct%x1f%s", p.Base, "--")
	if err != nil {
		return out
	}
	for line := range strings.Lines(merges) {
		f := strings.SplitN(strings.TrimSpace(line), "\x1f", 4)
		if len(f) < 4 || owned[f[0]] {
			continue
		}
		parents := strings.Fields(f[1])
		to, ok := idx[f[0]]
		if !ok || len(parents) < 2 {
			continue
		}
		l := Lane{Name: f[3], Status: StatusMerged, To: to}
		if mb, err := gitLine(p.Repo, "merge-base", parents[0], parents[1]); err == nil {
			l.From = idx[mb]
		}
		if n, err := gitLine(p.Repo, "rev-list", "--count", parents[0]+".."+parents[1]); err == nil {
			l.Count, _ = strconv.Atoi(n)
		}
		ct, _ := strconv.ParseInt(f[2], 10, 64)
		l.Start, l.End = series[l.From].Time, ct*1000
		out = append(out, l)
	}
	return out
}

func chatName(c Chat) string {
	if c.Short != "" {
		return c.Short
	}
	return c.Title
}
