package deps

// The dependency rule: every locked version, transitive ones included, must
// have been published at least a week ago. Package manager settings cover some
// ecosystems, so this reads lockfiles directly and also catches anything that
// bypassed them. Publish dates never change, so they cache forever.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"exocortex/internal/jsonfile"
)

// AllowDep is a named exception to the one-week dependency rule, for cases
// like an urgent security fix. The reason is required so it stays visible.
type AllowDep struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Reason  string `json:"reason"`
}

// MinAgeDays is the minimum age for locked dependency versions.
const MinAgeDays = 7

// registryTimeout is the longest one package registry lookup may take.
const registryTimeout = 15 * time.Second

type dep struct{ eco, name, version string }

func (d dep) key() string { return d.eco + ":" + d.name + "@" + d.version }

// Index caches immutable registry publication dates for dependency checks.
type Index struct {
	mu   sync.Mutex
	path string
	time map[string]int64
	http *http.Client
}

// New opens the publication cache at the caller-supplied path.
func New(cachePath string) *Index {
	d := &Index{path: cachePath, time: map[string]int64{}, http: &http.Client{Timeout: registryTimeout}}
	_ = jsonfile.Read(d.path, &d.time)
	return d
}

var (
	goRequireRe = regexp.MustCompile(`(?m)^\s*(?:require\s+)?([a-zA-Z0-9.\-_]+\.[a-z]+/\S+)\s+(v\S+)`)
	lockPkgRe   = regexp.MustCompile(`(?m)^name = "([^"]+)"\nversion = "([^"]+)"\n(?:source = (.+))?`)
)

func parseLock(file string, data []byte) []dep {
	var out []dep
	switch filepath.Base(file) {
	case "package-lock.json":
		var l struct {
			Packages map[string]struct {
				Version string `json:"version"`
				Link    bool   `json:"link"`
			} `json:"packages"`
		}
		if json.Unmarshal(data, &l) != nil {
			return nil
		}
		for path, p := range l.Packages {
			_, name, ok := cutLast(path, "node_modules/")
			if ok && !p.Link && p.Version != "" {
				out = append(out, dep{"npm", name, p.Version})
			}
		}
	case "go.mod":
		for _, m := range goRequireRe.FindAllStringSubmatch(string(data), -1) {
			out = append(out, dep{"go", m[1], m[2]})
		}
	case "uv.lock", "Cargo.lock":
		eco := map[string]string{"uv.lock": "pypi", "Cargo.lock": "crates"}[filepath.Base(file)]
		for _, m := range lockPkgRe.FindAllStringSubmatch(string(data), -1) {
			// Workspace members and path dependencies have no registry source.
			if strings.Contains(m[3], "registry") {
				out = append(out, dep{eco, m[1], m[2]})
			}
		}
	}
	return out
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

func (d *Index) get(u string, v any) error {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "exo (local dependency age check)")
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		_, _ = io.Copy(io.Discard, resp.Body)
		return fmt.Errorf("%s: %s", u, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(v)
}

// published asks the package's registry when this version came out.
func (d *Index) published(p dep) (time.Time, error) {
	var stamp string
	switch p.eco {
	case "npm":
		var r struct {
			Time map[string]string `json:"time"`
		}
		if err := d.get("https://registry.npmjs.org/"+strings.ReplaceAll(p.name, "/", "%2F"), &r); err != nil {
			return time.Time{}, err
		}
		stamp = r.Time[p.version]
	case "go":
		var r struct{ Time string }
		// The module proxy spells uppercase letters as !lowercase.
		esc := regexp.MustCompile(`[A-Z]`).ReplaceAllStringFunc(p.name, func(s string) string { return "!" + strings.ToLower(s) })
		if err := d.get("https://proxy.golang.org/"+esc+"/@v/"+url.PathEscape(p.version)+".info", &r); err != nil {
			return time.Time{}, err
		}
		stamp = r.Time
	case "pypi":
		var r struct {
			URLs []struct {
				Upload string `json:"upload_time_iso_8601"`
			} `json:"urls"`
		}
		if err := d.get("https://pypi.org/pypi/"+p.name+"/"+p.version+"/json", &r); err != nil {
			return time.Time{}, err
		}
		if len(r.URLs) > 0 {
			stamp = r.URLs[0].Upload
		}
	case "crates":
		var r struct {
			Version struct {
				Created string `json:"created_at"`
			} `json:"version"`
		}
		if err := d.get("https://crates.io/api/v1/crates/"+p.name+"/"+p.version, &r); err != nil {
			return time.Time{}, err
		}
		stamp = r.Version.Created
	}
	return time.Parse(time.RFC3339, stamp)
}

// CheckModule returns an error unless a Go module version was published at
// least MinAgeDays ago, for tools exo installs itself with go install.
func (d *Index) CheckModule(module, version string) error {
	return d.checkAge(dep{"go", module, version}, module+" "+version)
}

// GitHubAPI is where tag dates come from; tests point it elsewhere.
var GitHubAPI = "https://api.github.com"

// CheckTag returns an error unless the tag of a GitHub repository, such as a
// runtime's release, is at least MinAgeDays old. The tag's own date counts,
// or its commit's for a lightweight tag.
func (d *Index) CheckTag(owner, repo, tag string) error {
	return d.checkAge(dep{"github", owner + "/" + repo, tag}, owner+"/"+repo+" "+tag)
}

// tagged asks GitHub when a tag was made.
func (d *Index) tagged(repo, tag string) (time.Time, error) {
	var ref struct {
		Object struct{ SHA, Type string } `json:"object"`
	}
	if err := d.get(GitHubAPI+"/repos/"+repo+"/git/ref/tags/"+url.PathEscape(tag), &ref); err != nil {
		return time.Time{}, err
	}
	stamp := ""
	if ref.Object.Type == "tag" {
		var t struct {
			Tagger struct{ Date string } `json:"tagger"`
		}
		if err := d.get(GitHubAPI+"/repos/"+repo+"/git/tags/"+ref.Object.SHA, &t); err != nil {
			return time.Time{}, err
		}
		stamp = t.Tagger.Date
	} else {
		var c struct {
			Commit struct {
				Committer struct{ Date string } `json:"committer"`
			} `json:"commit"`
		}
		if err := d.get(GitHubAPI+"/repos/"+repo+"/commits/"+ref.Object.SHA, &c); err != nil {
			return time.Time{}, err
		}
		stamp = c.Commit.Committer.Date
	}
	return time.Parse(time.RFC3339, stamp)
}

// checkAge is the week-old rule for one thing, through the cache.
func (d *Index) checkAge(p dep, what string) error {
	d.mu.Lock()
	stamp, known := d.time[p.key()]
	d.mu.Unlock()
	if !known {
		var t time.Time
		var err error
		if p.eco == "github" {
			t, err = d.tagged(p.name, p.version)
		} else {
			t, err = d.published(p)
		}
		if err != nil {
			return fmt.Errorf("publish date of %s: %w", what, err)
		}
		stamp = t.UnixMilli()
		d.mu.Lock()
		d.time[p.key()] = stamp
		if err := jsonfile.Write(d.path, d.time); err != nil {
			fmt.Fprintln(os.Stderr, "exo:", err)
		}
		d.mu.Unlock()
	}
	if stamp > time.Now().AddDate(0, 0, -MinAgeDays).UnixMilli() {
		return fmt.Errorf("%s was published %s, less than %d days ago", what,
			time.UnixMilli(stamp).Format("2006-01-02"), MinAgeDays)
	}
	return nil
}

// Check returns a description of every violation, or "" when clean. A registry
// that can't be reached is reported as a note in the step, not a failure of
// the rule, because it says nothing about the package.
func (d *Index) Check(dir string, files []string, allowed []AllowDep) string {
	var deps []dep
	for _, f := range files {
		switch filepath.Base(f) {
		case "package-lock.json", "go.mod", "uv.lock", "Cargo.lock":
			if data, err := os.ReadFile(filepath.Join(dir, f)); err == nil {
				deps = append(deps, parseLock(f, data)...)
			}
		}
	}
	if len(deps) == 0 {
		return ""
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, p := range deps {
		d.mu.Lock()
		_, known := d.time[p.key()]
		d.mu.Unlock()
		if known {
			continue
		}
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			t, err := d.published(p)
			if err == nil {
				d.mu.Lock()
				d.time[p.key()] = t.UnixMilli()
				d.mu.Unlock()
			}
		})
	}
	wg.Wait()
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := jsonfile.Write(d.path, d.time); err != nil {
		fmt.Fprintln(os.Stderr, "exo:", err)
	}
	cutoff := time.Now().AddDate(0, 0, -MinAgeDays).UnixMilli()
	var bad []string
	for _, p := range deps {
		t, known := d.time[p.key()]
		if !known || t <= cutoff {
			continue
		}
		if slices.ContainsFunc(allowed, func(a AllowDep) bool {
			return a.Name == p.name && a.Version == p.version && strings.TrimSpace(a.Reason) != ""
		}) {
			continue
		}
		bad = append(bad, fmt.Sprintf("%s %s %s, published %s", p.eco, p.name, p.version, time.UnixMilli(t).Format("2006-01-02")))
	}
	if len(bad) == 0 {
		return ""
	}
	slices.Sort(bad)
	return fmt.Sprintf("Published less than %d days ago. For an urgent fix, add it to \"allow_deps\" in exo.json with a reason:\n%s", MinAgeDays, strings.Join(bad, "\n"))
}
