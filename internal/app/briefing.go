package app

// The Context settings page shows everything exo gives agents, case by case,
// as the registry in prompts.go assembles it for one project or for all.
// Editable segments save through the prompts section at the chosen level;
// locked ones render live from the project so the page shows what a chat
// there would get. See prompts.md.

import (
	"errors"
	"path/filepath"

	"exocortex/fields"
)

// briefingCase is one situation an agent is briefed in, with its segments in order.
type briefingCase struct {
	ID, Label, Help string
	Keys            []string
}

var briefingCases = []briefingCase{
	{ID: "worker_system", Label: "Worker system prompt",
		Help: "Opens every chat that isn't a guide. Fixed when the chat starts and reused on resume, so a change reaches the next chat.",
		Keys: append([]string{partHarness}, append(workerSystemKeys, partReadmeStack)...)},
	{ID: "guide_system", Label: "Guide system prompt",
		Help: "Opens a project's guide chat, fixed the same way.",
		Keys: append([]string{partHarness}, append(guideSystemKeys, partReadmeStack)...)},
	{ID: "approved_work", Label: "Approved work",
		Help: "How a worker chat for an approved task begins, and what each later turn carries.",
		Keys: []string{promptWorkerStart, partApprovedAbstract, promptWorkerResume}},
	{ID: "guide_turns", Label: "Guide turns",
		Help: "Before the person's words in a guide chat, and the automatic turn that asks for tasks.",
		Keys: []string{partGuideContext, promptGuideRefill}},
	{ID: "every_turn", Label: "Before the person's words",
		Help: "What a turn may carry ahead of the message, each only when it applies. The check policy is repeated when it changed since the chat started.",
		Keys: []string{partContextTray, partUnansweredCalls, promptCodewordNote, promptVoiceNote, partPicked, promptProposeRequest}},
	{ID: "hooks", Label: "Hooks",
		Help: "Added while a turn runs or as it ends.",
		Keys: []string{partReadmeHook, promptCommitNudge, promptCommitStyle}},
	{ID: "tools", Label: "exo's tools",
		Help: "How exo's own MCP tools describe themselves, and what ask and propose reply.",
		Keys: []string{promptToolQueue, promptToolQueueGuide, promptToolPropose, promptToolAsk, promptToolDone, promptToolSearch, promptToolReadChat}},
	{ID: "models", Label: "exo's own models",
		Help: "System prompts for the model calls exo makes itself. These have no project level.",
		Keys: []string{promptDecideSystem, promptVoiceRoute, partVoiceRouteGuide}},
}

// BriefingSegment is one segment as the page shows it at the chosen level.
type BriefingSegment struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
	Where string `json:"where"`
	// Lock says why the segment can't be edited; Editable is false then, and
	// also for a global segment at the project level.
	Lock     string `json:"lock,omitempty"`
	Global   bool   `json:"global,omitempty"`
	Editable bool   `json:"editable"`
	// Text is what an agent gets; Placeholder is what the level below gives.
	Text        string `json:"text"`
	Placeholder string `json:"placeholder,omitempty"`
	Tokens      int    `json:"tokens"`
}

type BriefingCase struct {
	ID       string            `json:"id"`
	Label    string            `json:"label"`
	Help     string            `json:"help"`
	Segments []BriefingSegment `json:"segments"`
}

// BriefingProject names a project the page can pick.
type BriefingProject struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// BriefingView is the Context page: the cases, the form that saves the editable
// segments at this level, and the projects to choose from.
type BriefingView struct {
	Project  string            `json:"project,omitempty"`
	Fields   []fields.Field    `json:"fields"`
	Values   map[string]any    `json:"values"`
	Cases    []BriefingCase    `json:"cases"`
	Projects []BriefingProject `json:"projects"`
}

// Briefing renders every case for a project, or for all projects when slug is empty.
func (a *App) Briefing(slug string) (BriefingView, error) {
	var p Project
	if slug != "" {
		var ok bool
		if p, ok = a.project(slug); !ok || slug == chatsProject {
			return BriefingView{}, errors.New("no such project")
		}
	}
	a.mu.RLock()
	global := clonePrompts(a.cfg.Prompts)
	var projects []BriefingProject
	for _, q := range a.projects {
		if q.Slug != chatsProject && !q.Archived {
			projects = append(projects, BriefingProject{q.Slug, q.Name})
		}
	}
	a.mu.RUnlock()
	view := BriefingView{Project: slug, Projects: projects}
	if slug == "" {
		view.Fields, view.Values = promptsSection.Fields, promptsSection.Values(global)
	} else {
		view.Fields, view.Values = projectPromptsSection.Fields, projectPromptsSection.Values(p.Prompts)
	}
	built := a.builtSegments(slug, p)
	for _, c := range briefingCases {
		bc := BriefingCase{ID: c.ID, Label: c.Label, Help: c.Help}
		for _, key := range c.Keys {
			s := segmentByKey(key)
			seg := BriefingSegment{Key: s.Key, Label: s.Label, Help: s.Help, Where: s.Where, Lock: s.Lock, Global: s.Global}
			if s.editable() {
				seg.Editable = slug == "" || !s.Global
				seg.Text = promptText(global, p, key)
				seg.Placeholder = s.Text
				if slug != "" {
					seg.Placeholder = promptText(global, Project{}, key)
				}
			} else {
				seg.Text = built[key]
			}
			seg.Tokens = estTokens(seg.Text)
			bc.Segments = append(bc.Segments, seg)
		}
		view.Cases = append(view.Cases, bc)
	}
	return view, nil
}

// builtSegments renders the locked segments: live from the project where there
// is one, else the framing an agent would see around it.
func (a *App) builtSegments(slug string, p Project) map[string]string {
	built := map[string]string{
		partApprovedAbstract: "Approved abstract (continue within this scope):\n{the task's abstract}",
		partContextTray:      "<context note=\"Attached by the person to this message, as of now. Files may change after.\">\n{files and file maps}\n</context>",
		partUnansweredCalls:  unansweredCalls([]Call{{Title: "{what was held}"}}),
		partPicked:           pickedText(Proposal{Options: []Option{{Label: "{option}", Description: "{its detail}"}}}, []int{0}),
		partVoiceRouteGuide:  voiceRouteGuide,
	}
	if slug == "" {
		return built
	}
	built[partCheckPolicy] = checkPolicyGuide(p, p.Dir(), a.limits().CommitMagnitude)
	if top, scope, err := a.contextDir(slug, ""); err == nil {
		built[partReadmeStack], _ = readmeStack(top, filepath.ToSlash(scope), nil)
	}
	built[partGuideContext] = a.guideContext(p, p.Dir())
	return built
}
