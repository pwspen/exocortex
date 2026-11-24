package app

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"exocortex/agent"
)

// Persist the estimate and its account snapshot together so a restart cannot
// charge the same movement twice. Older quota files contain just the embedding.
type quotaState struct {
	Quota
	Pacing quotaPacing `json:"pacing"`
}
type quotaPacing struct {
	Day    string                        `json:"day"`
	ReadAt map[string]int64              `json:"read_at"`
	Used   map[string]map[string]float64 `json:"used"` // project -> harness -> weekly fraction
}

func quotaDay(t time.Time) string { return t.UTC().Format(time.DateOnly) }

func weeklyWindow(q Quota) QuotaWindow {
	for _, w := range q.Windows {
		if w.Name == "seven_day" || w.Name == "10080m" {
			return w
		}
	}
	return QuotaWindow{}
}

func (a *App) recordQuotaLocked(c *Chat, name string, q Quota, now time.Time) {
	if len(q.Windows) == 0 {
		return
	}
	p := &a.pacing
	if p.ReadAt == nil {
		p.ReadAt = map[string]int64{}
	}
	if p.Day != quotaDay(now) || p.Used == nil {
		p.Day = quotaDay(now)
		p.Used = map[string]map[string]float64{}
	}
	prev := weeklyWindow(a.quota.ByAgent[name])
	w := weeklyWindow(q)
	if c != nil && (c.Role == roleGuide || c.Role == roleWorker) && w.Resets == prev.Resets && w.Resets > now.UnixMilli() && w.Used > prev.Used && quotaDay(time.UnixMilli(p.ReadAt[name])) == p.Day {
		if p.Used[c.Project] == nil {
			p.Used[c.Project] = map[string]float64{}
		}
		p.Used[c.Project][name] += w.Used - prev.Used
	}
	p.ReadAt[name] = now.UnixMilli()
}

type dispatchQuota struct {
	Supported    bool    `json:"supported"`
	Harness      string  `json:"harness"`
	Share        int     `json:"share"`
	Used         float64 `json:"used"`
	Target       float64 `json:"target"`
	Reason       string  `json:"reason"`
	GuideTokens  int64   `json:"guide_tokens"`
	WorkerTokens int64   `json:"worker_tokens"`
}

const reserve = 0.10
const finishGrace = 2 * time.Minute

// quotaForLocked uses weekly percentage points for both the estimate and target.
// Add today's observed project usage back before pacing the remaining days.
func (a *App) quotaForLocked(p Project, name string, now time.Time) dispatchQuota {
	d := dispatchQuota{Harness: name, Share: p.DailyShare[name], Supported: agent.Kinds[name].QuotaDispatch}
	q := a.quota.ByAgent[name]
	w := weeklyWindow(q)
	if a.pacing.Day == quotaDay(now) {
		d.Used = a.pacing.Used[p.Slug][name]
	}
	if w.Resets > now.UnixMilli() {
		days := math.Max(1, math.Ceil(float64(w.Resets-now.UnixMilli())/float64((24*time.Hour).Milliseconds())))
		spent := 0.0
		if a.pacing.Day == quotaDay(now) {
			for _, u := range a.pacing.Used {
				spent += u[name]
			}
		}
		d.Target = math.Max(0, 1-reserve-w.Used+spent) / days * float64(d.Share) / 100
	}
	short, known, _ := shortQuota(q, now.UnixMilli())
	switch {
	case !d.Supported:
		d.Reason = "Harness has no subscription quota readings"
	case d.Share == 0:
		d.Reason = "Automatic dispatch is off"
	case p.Archived:
		d.Reason = "Project is archived"
	case q.Status == "subscription_required":
		d.Reason = "Waiting for a subscription login"
	case q.Status == "rejected":
		d.Reason = "Provider rejected quota; waiting for a fresh reading"
	case w.Resets <= now.UnixMilli() || !known || now.UnixMilli()-a.pacing.ReadAt[name] > (30*time.Minute).Milliseconds():
		d.Reason = "Waiting for a fresh subscription quota reading"
	case short >= 1-reserve || slices.ContainsFunc(q.Windows, func(w QuotaWindow) bool { return w.Resets > now.UnixMilli() && w.Used >= 1-reserve }):
		d.Reason = "Holding the interactive reserve"
	case d.Used >= d.Target*.95:
		d.Reason = "Daily allocation reached"
	}
	return d
}

func (a *App) setDailyShare(slug, name string, share int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(p Project) bool { return p.Slug == slug })
	if i < 0 || slug == chatsProject || name == "" || share < 0 || share > 100 {
		return errors.New("choose a project, harness and daily share from 0 to 100")
	}
	ps := slices.Clone(a.projects)
	if share > 0 && !slices.ContainsFunc(a.cfg.Roster, func(s Slot) bool { return s.Agent == name && agent.Kinds[name].QuotaDispatch }) {
		return errors.New("choose a subscription harness in the roster")
	}
	total := share
	for j, p := range ps {
		if i != j {
			total += p.DailyShare[name]
		}
	}
	if total > 100 {
		return fmt.Errorf("daily shares for %s would total %d%%; allocate at most 100%%", name, total)
	}
	shares := maps.Clone(ps[i].DailyShare)
	if shares == nil {
		shares = map[string]int{}
	}
	if share == 0 {
		delete(shares, name)
	} else {
		shares[name] = share
	}
	ps[i].DailyShare = shares
	if err := saveProjects(ps); err != nil {
		return err
	}
	a.projects = ps
	return nil
}
