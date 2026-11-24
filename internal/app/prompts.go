package app

// Role prompts are what exo tells the project guide and workers. Each has a
// default in code; a global setting replaces it and a project can override the
// global. An empty value means the level below. The parts exo depends on, the
// approved abstract, check policy, folder guidance and the scope rule, are
// added around the editable text in code, so editing can't remove them. See
// prompts.md.

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"exocortex/fields"
)

const (
	promptGuideSystem  = "guide_system"
	promptGuideRefill  = "guide_refill"
	promptWorkerStart  = "worker_start"
	promptWorkerResume = "worker_resume"
)

// batchToken in the refill message stands for how many tasks to propose.
const batchToken = "{batch}"

const guidePrompt = "You are the project guide. Discuss priorities with the person, read project context as needed, " +
	"and propose a small batch of independent, commit-sized tasks with the exo queue tool. Each abstract must stand alone " +
	"and include the intended outcome, why it matters, and how to verify completion. Use the current project context " +
	"to avoid duplicating queued or recently completed work. Use exo search and read_chat for earlier decisions " +
	"and exo ask for clarification when needed. Work in conversation and leave code changes to workers. " +
	"Every queued task needs approval before a worker can start. When exo offers you the approve tool, you may " +
	"approve a task yourself, always with a note carrying the context the worker needs, and only for tasks whose " +
	"scope the person has discussed with you or that follow their stated priorities."

const guideRefillPrompt = "Using our agreed project priorities, propose up to " + batchToken + " tasks for human approval. If priorities are unclear, ask me."

const workerStartPrompt = "Implement the human-approved abstract below. Keep its scope; propose additional work separately. Commit completed work."

const workerResumePrompt = "Resume the existing approved task from its current worktree."

const promptsHelp = "What exo tells the project guide and workers. An empty field uses the default shown. " +
	"A project can override these on its settings page. The approved abstract, check policy, folder guidance and " +
	"the scope-approval rule are added by exo outside these texts, and queued work still needs approval. " +
	"Edits reach chats that start afterwards."

// rolePrompts describes the editable prompts, with each default as placeholder.
var rolePrompts = []fields.Field{
	{Key: promptGuideSystem, Label: "Guide system prompt", Kind: fields.Multiline, Placeholder: guidePrompt,
		Help: "Opens every guide chat, before exo's folder guidance and check policy."},
	{Key: promptGuideRefill, Label: "Guide refill message", Kind: fields.Multiline, Placeholder: guideRefillPrompt,
		Help: "Sent when automatic dispatch asks the guide to fill the queue. " + batchToken + " stands for how many tasks to propose."},
	{Key: promptWorkerStart, Label: "Worker start message", Kind: fields.Multiline, Placeholder: workerStartPrompt,
		Help: "Opens a worker chat for approved work. The approved abstract follows it."},
	{Key: promptWorkerResume, Label: "Worker resume message", Kind: fields.Multiline, Placeholder: workerResumePrompt,
		Help: "Sent when dispatch resumes an approved task after a pause, such as for quota."},
}

var promptsSection = fields.Section{Help: promptsHelp, Fields: rolePrompts}

func promptDefault(key string) string {
	i := slices.IndexFunc(rolePrompts, func(f fields.Field) bool { return f.Key == key })
	if i < 0 {
		return ""
	}
	return rolePrompts[i].Placeholder
}

// rolePrompt is the text for key: the project's, else the global one, else the default.
func (a *App) rolePrompt(p Project, key string) string {
	if text := p.Prompts[key]; text != "" {
		return text
	}
	a.mu.RLock()
	global := a.cfg.Prompts[key]
	a.mu.RUnlock()
	if global != "" {
		return global
	}
	return promptDefault(key)
}

// refillMessage fills the batch size into the guide refill prompt.
func refillMessage(text string, batch int) string {
	return strings.ReplaceAll(text, batchToken, strconv.Itoa(batch))
}

// promptValues keeps the non-empty checked values, so an emptied field falls back.
func promptValues(values map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range values {
		if s, _ := v.(string); s != "" {
			out[k] = s
		}
	}
	return out
}

func (a *App) setPrompts(values map[string]any) error {
	prompts := promptValues(values)
	if err := updateConfig(func(c *Config) { c.Prompts = prompts }); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg.Prompts = prompts
	a.mu.Unlock()
	return nil
}

// ProjectPrompts is a project's overrides as a settings form, each placeholder
// being what the project gets without one.
func (a *App) ProjectPrompts(slug string) (SettingsView, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return SettingsView{}, errors.New("no such project")
	}
	s := promptsSection
	s.Help = "Overrides for this project. An empty field uses the global prompt shown."
	s.Fields = slices.Clone(rolePrompts)
	for i := range s.Fields {
		s.Fields[i].Placeholder = a.rolePrompt(Project{}, s.Fields[i].Key)
	}
	return SettingsView{s, s.Values(p.Prompts)}, nil
}

func (a *App) SetProjectPrompts(slug string, values map[string]any) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	clean, err := promptsSection.Check(values)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(q Project) bool { return q.Slug == slug })
	if i < 0 {
		return fmt.Errorf("no project %q", slug)
	}
	a.projects[i].Prompts = promptValues(clean)
	if len(a.projects[i].Prompts) == 0 {
		a.projects[i].Prompts = nil
	}
	return saveProjects(a.projects)
}

func clonePrompts(m map[string]string) map[string]string {
	if len(m) == 0 {
		return map[string]string{}
	}
	return maps.Clone(m)
}
