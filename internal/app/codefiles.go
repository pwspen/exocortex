package app

// Which tracked paths are code we wrote, rather than vendored, generated or
// test code. The file map, checks and README rules share these.

import (
	"path/filepath"
	"regexp"
	"strings"
)

// codeExts names what counts as code we wrote, including languages exo doesn't
// run checks for. Prose and config never count.
var codeExts = map[string]string{
	".go": "Go", ".py": "Python", ".pyi": "Python", ".ts": "TypeScript", ".tsx": "TypeScript", ".mts": "TypeScript", ".cts": "TypeScript",
	".js": "JavaScript", ".jsx": "JavaScript", ".mjs": "JavaScript", ".cjs": "JavaScript", ".rs": "Rust",
	".c": "C", ".h": "C", ".cc": "C++", ".cpp": "C++", ".hpp": "C++", ".java": "Java", ".kt": "Kotlin", ".swift": "Swift",
	".rb": "Ruby", ".sh": "Shell", ".bash": "Shell", ".zsh": "Shell", ".sql": "SQL", ".css": "CSS", ".scss": "CSS", ".html": "HTML",
}

var (
	vendoredDirs = []string{"node_modules", "vendor", "third_party", "third-party", "dist", "build", "target", "out",
		"__pycache__", ".venv", "venv", ".next", ".nuxt", "coverage", "bower_components", "site-packages", "Pods"}
	generatedFile = regexp.MustCompile(`(\.min\.(js|css)$|\.pb\.go$|_pb2(_grpc)?\.pyi?$|\.generated\.|\.gen\.(go|ts)$|_generated\.go$|\.d\.ts$)`)
	testDirs      = []string{"test", "tests", "__tests__", "__test__", "spec", "specs", "testdata", "fixtures", "e2e"}
	testFile      = regexp.MustCompile(`(_test\.(go|py|rs|c|cc|cpp)$|\.(test|spec)\.[cm]?[jt]sx?$|(^|/)test\.[cm]?js$|(^|/)test_[^/]*\.py$|(^|/)conftest\.py$|Tests?\.(java|kt|swift)$)`)
)

func hasDir(path string, dirs []string) bool {
	parts := strings.Split(path, "/")
	for _, p := range parts[:len(parts)-1] {
		for _, d := range dirs {
			if strings.EqualFold(p, d) {
				return true
			}
		}
	}
	return false
}

func isVendored(path string) bool {
	return hasDir(path, vendoredDirs) || generatedFile.MatchString(path)
}

func isTest(path string) bool { return hasDir(path, testDirs) || testFile.MatchString(path) }

// countsAsCode returns the language a tracked path counts under, or "".
func countsAsCode(path string) string {
	if isVendored(path) || isTest(path) {
		return ""
	}
	return codeExts[strings.ToLower(filepath.Ext(path))]
}
