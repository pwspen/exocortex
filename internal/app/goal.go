package app

// Every project states a goal, and the README is where it lives: agents already
// get the README stack at chat start, so a goal written there reaches every
// turn and its history is the git history of that paragraph. A private goal in
// exo's settings exists only for repos whose README isn't the person's to edit.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"exocortex/fields"
)

// Goal is what a project is for, with where it was read from: "readme" with the
// file, "private" from settings, or "" when nothing states one.
type Goal struct {
	Text   string `json:"text"`
	Source string `json:"source"`
	File   string `json:"file,omitempty"`
}

// goalMaxChars caps what the Overview shows and what a prompt carries.
const goalMaxChars = 1200

var (
	headingRe     = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	goalHeadingRe = regexp.MustCompile(`(?i)^(goals?|purpose|mission|why\b.*|what .*(is for|this is)|about)$`)
	skipLineRe    = regexp.MustCompile(`^(!\[|\[!\[|<!--|<[a-zA-Z/]|\|)`)
)

// readmeGoal picks a README's statement of purpose: the first paragraph under
// a heading like Goal, Purpose or Why, else the first paragraph after the
// title. Code blocks, images, badges, HTML and tables are skipped.
func readmeGoal(markdown string) string {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	paragraphAfter := func(start int) string {
		var para []string
		fenced := false
		for _, line := range lines[start:] {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				fenced = !fenced
				continue
			}
			if fenced {
				continue
			}
			if headingRe.MatchString(t) {
				if len(para) > 0 {
					break
				}
				return ""
			}
			if t == "" || skipLineRe.MatchString(t) {
				if len(para) > 0 {
					break
				}
				continue
			}
			para = append(para, t)
		}
		return clipWords(strings.Join(para, " "), goalMaxChars)
	}
	title := -1
	for i, line := range lines {
		m := headingRe.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		if goalHeadingRe.MatchString(m[2]) {
			if text := paragraphAfter(i + 1); text != "" {
				return text
			}
		}
		if title < 0 {
			title = i
		}
	}
	return paragraphAfter(title + 1)
}

func clipWords(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := strings.LastIndex(s[:n], " ")
	if cut < n/2 {
		cut = n
	}
	return strings.TrimSpace(s[:cut]) + "…"
}

// projectGoal reads the project folder's README, then the repo root's for a
// folder project, before falling back to the private goal.
func projectGoal(p Project) Goal {
	dirs := []string{p.Dir()}
	if p.Path != "." && p.Path != "" {
		dirs = append(dirs, p.Repo)
	}
	for _, dir := range dirs {
		file := filepath.Join(dir, "README.md")
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		if text := readmeGoal(string(data)); text != "" {
			rel, err := filepath.Rel(p.Repo, file)
			if err != nil {
				rel = file
			}
			return Goal{Text: text, Source: "readme", File: filepath.ToSlash(rel)}
		}
	}
	if p.Goal != "" {
		return Goal{Text: clipWords(p.Goal, goalMaxChars), Source: "private"}
	}
	return Goal{}
}

// privateGoalText is the system prompt segment for a private goal; nothing
// when the project has none, since a README goal arrives in the README stack.
func privateGoalText(p Project) string {
	if strings.TrimSpace(p.Goal) == "" {
		return ""
	}
	return "The person's goal for this project, kept in exo rather than the repository because its README isn't theirs to edit: " +
		strings.TrimSpace(p.Goal) + "\nRead each request against this goal. If a request or its family of problems would be better served by a change higher up, say so; if requests drift from the goal, ask whether it should change."
}

var projectGoalSection = fields.Section{
	Help: "A project's goal belongs in its README, where every agent reads it and its history is the file's. " +
		"Set a private goal here only for a repository whose README isn't yours to edit. It reaches agents as a system prompt segment and never enters the repository.",
	Fields: []fields.Field{{Key: "goal", Label: "Private goal", Kind: fields.Multiline,
		Help: "Empty when the README states the goal.", Placeholder: "What you want from this project, in a few sentences."}},
}

func (a *App) ProjectGoalSettings(slug string) (SettingsView, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return SettingsView{}, errors.New("no such project")
	}
	return SettingsView{projectGoalSection, projectGoalSection.Values(p)}, nil
}

func (a *App) SetProjectGoal(slug string, values map[string]any) error {
	if slug == chatsProject {
		return errors.New("the Chats workspace is managed by exo")
	}
	clean, err := projectGoalSection.Check(values)
	if err != nil {
		return err
	}
	goal, _ := clean["goal"].(string)
	if len(goal) > goalMaxChars {
		return fmt.Errorf("Private goal: keep it under %d characters; the README can hold the rest", goalMaxChars)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	i := slices.IndexFunc(a.projects, func(q Project) bool { return q.Slug == slug })
	if i < 0 {
		return fmt.Errorf("no project %q", slug)
	}
	a.projects[i].Goal = goal
	return saveProjects(a.projects)
}
