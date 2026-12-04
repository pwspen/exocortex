package app

// Commit message and identity rules. The commit-msg hook checks a message as
// it's written; after turns and before merges exo checks every commit since
// the base. See web/src/projects/checks.md.

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"exocortex/fields"
)

// defaultTitleMax is the title limit for a project that hasn't set one.
const defaultTitleMax = 72

// CommitRules are a project's commit message and identity rules. Zero values
// leave a rule off, except TitleMax, which falls back to defaultTitleMax.
type CommitRules struct {
	TitleMax     int    `json:"title_max,omitempty"`
	TitlePattern string `json:"title_pattern,omitempty"`
	// BodyOver requires a description on commits changing more lines than this.
	BodyOver int `json:"body_over,omitempty"`
	// BodyMax is the most description lines, not counting trailers.
	BodyMax     int    `json:"body_max,omitempty"`
	AuthorName  string `json:"author_name,omitempty"`
	AuthorEmail string `json:"author_email,omitempty"`
}

func (r CommitRules) titleMax() int {
	if r.TitleMax > 0 {
		return r.TitleMax
	}
	return defaultTitleMax
}

// clip shortens a title exo writes to at most n characters.
func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// env makes git use the project's identity for the given roles, AUTHOR and
// COMMITTER. Parts the project hasn't set are left to git's configuration.
func (r CommitRules) env(roles ...string) []string {
	var env []string
	for _, role := range roles {
		if r.AuthorName != "" {
			env = append(env, "GIT_"+role+"_NAME="+r.AuthorName)
		}
		if r.AuthorEmail != "" {
			env = append(env, "GIT_"+role+"_EMAIL="+r.AuthorEmail)
		}
	}
	return env
}

// exoConfig is the identity for commits exo makes itself: the project's, or exo's.
func (r CommitRules) exoConfig() []string {
	return []string{"-c", "user.name=" + cmp.Or(r.AuthorName, "exo"), "-c", "user.email=" + cmp.Or(r.AuthorEmail, "exo@localhost")}
}

// who names the identity the project has set, or the parts of it.
func (r CommitRules) who() string {
	if r.AuthorEmail == "" {
		return r.AuthorName
	}
	return strings.TrimSpace(r.AuthorName + " <" + r.AuthorEmail + ">")
}

var emailRe = regexp.MustCompile(`^[^\s<>@]+@[^\s<>@]+$`)

var commitRulesSection = fields.Section{
	Help: "Rules for every commit this project's chats make. The commit hook checks each message, and merges check " +
		"every commit since the base. Set an author to have agents and exo commit as it; merges then reject commits by anyone else.",
	Fields: []fields.Field{
		{Key: "title_max", Label: "Title length", Help: "Most characters in a commit title.", Kind: fields.Number, Min: 20, Max: 200},
		{Key: "title_pattern", Label: "Title format", Kind: fields.Text,
			Help:    "A regular expression every title must match. Leave empty to allow any.",
			Suggest: []string{`^[A-Z].*[^.]$`, `^(feat|fix|docs|refactor|test|chore)(\(.+\))?!?: .+`},
			CheckText: func(s string) error {
				_, err := regexp.Compile(s)
				return err
			}},
		{Key: "body_over", Label: "Description required over", Kind: fields.Number,
			Help: "Require a description on commits changing more lines than this. 0 never requires one."},
		{Key: "body_max", Label: "Description length", Kind: fields.Number,
			Help: "Most lines in a description, not counting trailers. 0 for no limit."},
		{Key: "author_name", Label: "Author name", Kind: fields.Text, CheckText: func(s string) error {
			if strings.ContainsAny(s, "<>\n") {
				return errors.New("a name can't contain <, > or line breaks")
			}
			return nil
		}},
		{Key: "author_email", Label: "Author email", Kind: fields.Text, CheckText: func(s string) error {
			if !emailRe.MatchString(s) {
				return errors.New("needs an address like you@example.com")
			}
			return nil
		}},
	},
}

// ProjectCommitRules shows the rules, with the repo's own identity as the
// author placeholders.
func (a *App) ProjectCommitRules(slug string) (SettingsView, error) {
	p, ok := a.project(slug)
	if !ok || slug == chatsProject {
		return SettingsView{}, errors.New("no such project")
	}
	s := commitRulesSection
	s.Fields = slices.Clone(s.Fields)
	for i, f := range s.Fields {
		switch f.Key {
		case "author_name":
			s.Fields[i].Placeholder, _ = gitLine(p.Repo, "config", "user.name")
		case "author_email":
			s.Fields[i].Placeholder, _ = gitLine(p.Repo, "config", "user.email")
		}
	}
	r := p.Commits
	r.TitleMax = r.titleMax()
	return SettingsView{s, s.Values(r)}, nil
}

func (a *App) SetCommitRules(slug string, values map[string]any) error {
	clean, err := commitRulesSection.Check(values)
	if err != nil {
		return err
	}
	var r CommitRules
	if err := fields.Into(clean, &r); err != nil {
		return err
	}
	if r.TitleMax == defaultTitleMax {
		r.TitleMax = 0
	}
	if err := a.changeProjectChecks(slug, func(p *Project) error {
		p.Commits = r
		return nil
	}); err != nil {
		return err
	}
	a.pushIdentity(slug)
	return nil
}

// trailerRe matches a git trailer line, such as Co-Authored-By or Exo-Chat.
var trailerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*: \S`)

// splitMessage returns a commit message's title, its first paragraph as git
// reads it, and its description lines, leaving out comments, blank lines and
// a closing block of trailers.
func splitMessage(msg string) (title string, body []string) {
	var paras [][]string
	var cur []string
	for line := range strings.SplitSeq(msg, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if strings.HasPrefix(line, "#") {
			continue
		}
		if line == "" {
			if len(cur) > 0 {
				paras, cur = append(paras, cur), nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		paras = append(paras, cur)
	}
	if len(paras) == 0 {
		return "", nil
	}
	title = strings.Join(paras[0], " ")
	rest := paras[1:]
	if n := len(rest); n > 0 && !slices.ContainsFunc(rest[n-1], func(l string) bool { return !trailerRe.MatchString(l) }) {
		rest = rest[:n-1]
	}
	for _, p := range rest {
		body = append(body, p...)
	}
	return title, body
}

// messageProblems says how a message breaks the rules, for a commit changing
// the given number of lines.
func messageProblems(msg string, changed int, r CommitRules) []string {
	title, body := splitMessage(msg)
	if title == "" {
		return []string{"has no title"}
	}
	var out []string
	if n := utf8.RuneCountInString(title); n > r.titleMax() {
		out = append(out, fmt.Sprintf("has a %d-character title, over the limit of %d", n, r.titleMax()))
	}
	if r.TitlePattern != "" {
		if re, err := regexp.Compile(r.TitlePattern); err == nil && !re.MatchString(title) {
			out = append(out, fmt.Sprintf("has a title that doesn't match %s", r.TitlePattern))
		}
	}
	if r.BodyOver > 0 && changed > r.BodyOver && len(body) == 0 {
		out = append(out, fmt.Sprintf("changes %s lines but has no description, which commits over %s lines need",
			lines(changed), lines(r.BodyOver)))
	}
	if r.BodyMax > 0 && len(body) > r.BodyMax {
		out = append(out, fmt.Sprintf("has a %d-line description, over the limit of %d", len(body), r.BodyMax))
	}
	return out
}

// messageGuide tells agents the message rules in the check policy.
func messageGuide(r CommitRules) string {
	text := fmt.Sprintf(" Commit titles may have at most %d characters", r.titleMax())
	if r.TitlePattern != "" {
		text += " and must match the regular expression " + r.TitlePattern
	}
	text += "."
	if r.BodyOver > 0 {
		text += fmt.Sprintf(" Commits changing more than %s lines need a description.", lines(r.BodyOver))
	}
	if r.BodyMax > 0 {
		text += fmt.Sprintf(" Descriptions may have at most %d lines, not counting trailers.", r.BodyMax)
	}
	return text
}

// messageCommand backs the commit-msg hook. It checks the message against
// each project with staged files, or every project here for a commit that
// stages nothing, such as a reword.
func (a *App) messageCommand(path, index string) error {
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	ps, top, err := a.projectsHere(wd)
	if err != nil {
		return err
	}
	msg, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	staged, err := gitEnvRaw(top, indexEnv(index), "diff", "--cached", "--no-renames", "--numstat")
	if err != nil {
		return err
	}
	failed := false
	for _, p := range ps {
		if !p.CheckPolicy.enabled("commit_message") || !stagesUnder(staged, p.Path) {
			continue
		}
		adds, dels := numstatSize(staged, loadRepoConfig(filepath.Join(top, p.Path)).Exempt)
		if problems := messageProblems(string(msg), adds+dels, p.Commits); len(problems) > 0 {
			failed = true
			fmt.Printf("✕ %s commit message\nThis commit %s.\n", p.Name, strings.Join(problems, ", and "))
		}
	}
	if failed {
		os.Exit(1)
	}
	return nil
}

// stagesUnder reports whether a numstat touches the project at path, or
// is empty, which every project here checks.
func stagesUnder(numstat, path string) bool {
	if strings.TrimSpace(numstat) == "" || path == "." {
		return true
	}
	for line := range strings.SplitSeq(numstat, "\n") {
		if f := strings.SplitN(line, "\t", 3); len(f) == 3 && strings.HasPrefix(f[2], path+"/") {
			return true
		}
	}
	return false
}

// branchCommitRules checks each commit since the branch left base. Commits
// already on GitHub's base are someone else's to word, so they're skipped.
func branchCommitRules(dir, base string, policy CheckPolicy, r CommitRules, exemptions []string) []CheckStep {
	checkMessages, checkAuthor := policy.enabled("commit_message"), policy.enabled("commit_author") && r.who() != ""
	if !checkMessages && !checkAuthor {
		return nil
	}
	fail := func(err error) []CheckStep { return []CheckStep{{Step: "commit_message", Output: err.Error()}} }
	mb, revs, err := branchRange(dir, base)
	if err != nil {
		return fail(err)
	}
	out, err := git(dir, append([]string{"log", "--no-renames", "--numstat", "--format=%x00%h%x1f%an%x1f%ae%x1f%cn%x1f%ce%x1f%p%x1f%B%x1e"}, revs...)...)
	if err != nil {
		return fail(err)
	}
	var messages, authors []string
	for _, rec := range strings.Split(out, "\x00")[1:] {
		head, stats, _ := strings.Cut(rec, "\x1e")
		f := strings.SplitN(head, "\x1f", 7)
		if len(f) < 7 {
			continue
		}
		sha, msg := f[0], f[6]
		title, _ := splitMessage(msg)
		what := fmt.Sprintf("Commit %s %q", sha, title)
		merge := strings.Contains(f[5], " ")
		if checkMessages && !merge {
			adds, dels := numstatSize(stats, exemptions)
			if problems := messageProblems(msg, adds+dels, r); len(problems) > 0 {
				messages = append(messages, what+" "+strings.Join(problems, ", and ")+".")
			}
		}
		if checkAuthor {
			for _, who := range [][3]string{{"authored", f[1], f[2]}, {"committed", f[3], f[4]}} {
				if r.AuthorName != "" && who[1] != r.AuthorName || r.AuthorEmail != "" && !strings.EqualFold(who[2], r.AuthorEmail) {
					authors = append(authors, fmt.Sprintf("%s was %s by %s <%s>.", what, who[0], who[1], who[2]))
				}
			}
		}
	}
	var steps []CheckStep
	if checkMessages {
		step := CheckStep{Step: "commit_message", OK: len(messages) == 0}
		if !step.OK {
			step.Output = strings.Join(messages[:min(len(messages), listedFiles)], "\n") +
				"\nReword these, with git commit --amend for the last commit or by resetting to before one and committing again."
		}
		steps = append(steps, step)
	}
	if checkAuthor {
		step := CheckStep{Step: "commit_author", OK: len(authors) == 0}
		if !step.OK {
			step.Output = strings.Join(authors[:min(len(authors), listedFiles)], "\n") +
				"\nThis project's commits must be by " + r.who() + ". Recommit these with: " +
				r.identityPrefix() + "git rebase --exec 'git commit --amend --no-edit --reset-author' " + mb
		}
		steps = append(steps, step)
	}
	return steps
}

// addCommitRules checks a chat's commits here, like addCommitSize: their
// messages, author and secrets.
func (a *App) addCommitRules(res *CheckResult, p Project, worktree string) {
	if current, ok := a.project(p.Slug); ok {
		p = current
	}
	dir := filepath.Join(worktree, p.Path)
	exemptions := loadRepoConfig(dir).Exempt
	steps := branchCommitRules(dir, p.Base, p.CheckPolicy, p.Commits, exemptions)
	if p.CheckPolicy.enabled("secrets") {
		steps = append(steps, branchSecrets(dir, p.Base, projectPrefix(p), exemptions))
	}
	for _, step := range steps {
		res.Steps = append(res.Steps, step)
		res.OK = res.OK && step.OK
	}
}
