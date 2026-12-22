package ignore

import (
	"bufio"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// DefaultPatterns are excluded from snapshots and undo unless explicitly overridden.
var DefaultPatterns = []string{
	".git/objects",
	".git/lfs",
	".git/HEAD",
	".git/index",
	".git/refs",
	".git/logs",
	".git/hooks",
	".git/config",
	".git/info",
	".git/packed-refs",
	".git/COMMIT_EDITMSG",
	".git/FETCH_HEAD",
	".git/ORIG_HEAD",
	".git/MERGE_HEAD",
	"node_modules",
	".venv",
	"venv",
	"__pycache__",
	"target",
	"dist",
	"build",
	".next",
	".turbo",
	".cache",
	"*.tmp",
	".aguard-snapshots",
}

type rule struct {
	pattern  string
	negate   bool
	dirOnly  bool
	anchored bool
	hasSlash bool
}

// Matcher evaluates gitignore-style patterns against slash-separated relative paths.
type Matcher struct {
	rules []rule
}

// New builds a Matcher from pattern lines (comments starting with # ignored).
func New(patterns ...string) *Matcher {
	m := &Matcher{}
	for _, raw := range patterns {
		m.Add(raw)
	}
	return m
}

// Load builds a Matcher starting with DefaultPatterns (unless includeDefaults is false),
// extraPatterns, and patterns from <repoRoot>/.aguardignore if present.
func Load(repoRoot string, includeDefaults bool, extraPatterns []string) *Matcher {
	m := &Matcher{}
	if includeDefaults {
		for _, p := range DefaultPatterns {
			m.Add(p)
		}
	}
	for _, p := range extraPatterns {
		m.Add(p)
	}
	if repoRoot != "" {
		f, err := os.Open(filepath.Join(repoRoot, ".aguardignore"))
		if err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				m.Add(sc.Text())
			}
		}
	}
	return m
}

// Add appends a single gitignore-style pattern line.
func (m *Matcher) Add(raw string) {
	line := strings.TrimRight(raw, "\r\n")
	if line == "" {
		return
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return
	}
	r := rule{}
	if strings.HasPrefix(trimmed, `\!`) || strings.HasPrefix(trimmed, `\#`) {
		trimmed = trimmed[1:]
	} else if strings.HasPrefix(trimmed, "!") {
		r.negate = true
		trimmed = trimmed[1:]
	}
	if strings.HasSuffix(trimmed, "/") {
		r.dirOnly = true
		trimmed = strings.TrimSuffix(trimmed, "/")
	}
	if strings.HasPrefix(trimmed, "/") {
		r.anchored = true
		trimmed = strings.TrimPrefix(trimmed, "/")
	}
	trimmed = filepath.ToSlash(trimmed)
	trimmed = strings.TrimPrefix(trimmed, "./")
	if trimmed == "" {
		return
	}
	r.hasSlash = strings.Contains(trimmed, "/")
	r.pattern = trimmed
	m.rules = append(m.rules, r)
}

// IsExcluded reports whether relPath (slash-separated, relative to repo root)
// should be excluded. Also protects .git/ internals unless overridden.
func (m *Matcher) IsExcluded(relPath string, isDir bool) bool {
	p := cleanRel(relPath)
	if p == "" || p == "." {
		return false
	}
	// Never match inside excluded parent dirs when a rule matches an ancestor.
	if m.matchesDirect(p, isDir) {
		return true
	}
	// Check ancestor directories (e.g., node_modules/foo/bar.js).
	idx := len(p)
	for {
		slash := strings.LastIndexByte(p[:idx], '/')
		if slash < 0 {
			break
		}
		parent := p[:slash]
		if m.matchesDirect(parent, true) {
			return true
		}
		idx = slash
	}
	return false
}

func (m *Matcher) matchesDirect(p string, isDir bool) bool {
	excluded := false
	for _, r := range m.rules {
		if r.dirOnly && !isDir {
			continue
		}
		matched := false
		if r.anchored || r.hasSlash {
			matched = matchGlob(r.pattern, p)
		} else {
			matched = matchGlob(r.pattern, path.Base(p))
		}
		if matched {
			excluded = !r.negate
		}
	}
	return excluded
}

// MatchPathGlob matches a user-supplied --path glob (supporting **, *, ?).
func MatchPathGlob(pattern, relPath string) bool {
	if pattern == "" {
		return true
	}
	pat := cleanRel(pattern)
	p := cleanRel(relPath)
	if pat == "" || pat == "." {
		return true
	}
	if !strings.Contains(pat, "/") {
		if matchGlob(pat, path.Base(p)) {
			return true
		}
	}
	return matchGlob(pat, p)
}

func cleanRel(p string) string {
	s := filepath.ToSlash(p)
	s = strings.TrimPrefix(s, "./")
	s = strings.TrimPrefix(s, "/")
	s = path.Clean(s)
	if s == "." {
		return ""
	}
	return s
}

// matchGlob supports '*', '?', character classes via path.Match, and '**' across slashes.
func matchGlob(pattern, str string) bool {
	if pattern == str {
		return true
	}
	if !strings.Contains(pattern, "**") {
		ok, err := path.Match(pattern, str)
		return err == nil && ok
	}
	parts := strings.Split(pattern, "**")
	return matchDoubleStar(parts, str)
}

func matchDoubleStar(parts []string, s string) bool {
	if len(parts) == 1 {
		ok, err := path.Match(parts[0], s)
		return err == nil && ok
	}
	head := parts[0]
	tail := parts[1:]
	if head == "" {
		// Leading ** matches empty or any prefix ending at '/' (or whole string when tail empty).
		if matchDoubleStar(tail, s) {
			return true
		}
		for i := 0; i < len(s); i++ {
			if s[i] == '/' {
				if matchDoubleStar(tail, s[i+1:]) {
					return true
				}
			}
			// Also handle suffix right after '**' like '**foo'
			if len(tail[0]) > 0 && tail[0][0] != '/' && matchDoubleStar(tail, s[i:]) {
				return true
			}
		}
		return matchDoubleStar(tail, "")
	}
	// Match head against a prefix of s.
	if strings.HasSuffix(head, "/") {
		trimmedHead := strings.TrimSuffix(head, "/")
		for i := 0; i <= len(s); i++ {
			if i == len(s) || s[i] == '/' {
				if ok, err := path.Match(trimmedHead, s[:i]); err == nil && ok {
					rest := ""
					if i < len(s) {
						rest = s[i+1:]
					}
					// ** after '/' can match zero or more directories.
					if matchDoubleStar(append([]string{""}, tail...), rest) {
						return true
					}
				}
			}
		}
		return false
	}
	for i := 0; i <= len(s); i++ {
		if ok, err := path.Match(head, s[:i]); err == nil && ok {
			if matchDoubleStar(tail, s[i:]) {
				return true
			}
		}
	}
	return false
}
