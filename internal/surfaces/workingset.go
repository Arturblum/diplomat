package surfaces

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/policy"
	"github.com/Arturblum/agent-diplomat/internal/pouch"
)

// WorkingSet is what a developer is changing right now relative to the team's default branch.
type WorkingSet struct {
	Branch   string
	Base     string
	Surfaces []message.Surface
	// Contents holds the text of changed, share-policy-allowed files. It stays local (used to find
	// which of my files reference a peer's changed surface); it is never sent anywhere.
	Contents map[string]string
}

// Compute builds the working set: committed changes since the merge-base with the default
// branch, plus staged, unstaged and untracked files. Denied paths are never read.
func Compute(g *pouch.Git, share policy.Share) (*WorkingSet, error) {
	ws := &WorkingSet{Contents: map[string]string{}}
	if b, err := g.Out("rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		ws.Branch = strings.TrimSpace(b)
	}
	base := "HEAD"
	if def := g.DefaultRef(); def != "HEAD" {
		if mb, err := g.Out("merge-base", "HEAD", def); err == nil && strings.TrimSpace(mb) != "" {
			base = strings.TrimSpace(mb)
		}
	}
	ws.Base = base
	out, err := g.Out("diff", "-U0", "--no-color", "--no-ext-diff", "--no-renames", base)
	if err != nil {
		return nil, err
	}
	files := ParseDiff(out)
	if un, err := g.Out("ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		var paths []string
		for _, p := range strings.Split(un, "\x00") {
			if p != "" {
				paths = append(paths, p)
			}
		}
		files = append(files, untrackedAsAdded(g.Dir, paths)...)
	}
	var allowed []FileDiff
	for _, f := range files {
		if f.Path != "" && share.PathAllowed(f.Path) {
			allowed = append(allowed, f)
			if f.Status != "remove" && len(ws.Contents) < 200 {
				if b, err := os.ReadFile(filepath.Join(g.Dir, f.Path)); err == nil && len(b) <= 200<<10 && strings.IndexByte(string(b), 0) < 0 {
					ws.Contents[f.Path] = string(b)
				}
			}
		}
	}
	ws.Surfaces = Detect(allowed, ws.Contents)
	return ws, nil
}

// Use is a place in my working set that references a peer's changed surface.
type Use struct {
	File string
	Line int
}

var (
	wordCache = map[string]*regexp.Regexp{}
	wordMu    sync.Mutex
)

func word(s string) *regexp.Regexp {
	wordMu.Lock()
	defer wordMu.Unlock()
	if re, ok := wordCache[s]; ok {
		return re
	}
	re := regexp.MustCompile(`\b` + regexp.QuoteMeta(s) + `\b`)
	wordCache[s] = re
	return re
}

// FindUses looks through my working-set files for references to a surface.
func FindUses(contents map[string]string, s message.Surface) []Use {
	var needles []string // all of these must appear in a file for it to count
	switch s.Kind {
	case "symbol":
		parts := strings.Split(s.Key, ".")
		last := parts[len(parts)-1]
		if len(last) < 4 && len(parts) == 1 {
			return nil // too short to search for without drowning in noise
		}
		needles = append(needles, last)
		if len(parts) > 1 {
			needles = append(needles, parts[len(parts)-2])
		}
	case "route":
		p := strings.SplitN(s.Key, " ", 2)[1]
		if i := strings.IndexAny(p, "{:*"); i > 1 {
			p = p[:i]
		}
		return grepAll(contents, func(l string) bool { return strings.Contains(l, strings.TrimRight(p, "/")) && len(p) > 3 })
	case "schema":
		name := s.Key[strings.IndexByte(s.Key, ':')+1:]
		if strings.HasPrefix(s.Key, "migration:") || len(name) < 4 {
			return nil
		}
		needles = append(needles, name)
	case "config":
		name := strings.TrimPrefix(s.Key, "env:")
		if i := strings.LastIndexAny(name, ":."); i >= 0 {
			name = name[i+1:]
		}
		if len(name) < 4 {
			return nil
		}
		needles = append(needles, name)
	case "dependency":
		name := s.Key[strings.IndexByte(s.Key, ':')+1:]
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		needles = append(needles, name)
	default:
		return nil
	}
	var out []Use
	files := make([]string, 0, len(contents))
	for f := range contents {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		body := contents[f]
		ok := true
		for _, n := range needles {
			if !word(n).MatchString(body) {
				ok = false
			}
		}
		if !ok {
			continue
		}
		for i, l := range strings.Split(body, "\n") {
			if word(needles[0]).MatchString(l) {
				out = append(out, Use{File: f, Line: i + 1})
				break
			}
		}
	}
	return out
}

func grepAll(contents map[string]string, match func(string) bool) []Use {
	var out []Use
	files := make([]string, 0, len(contents))
	for f := range contents {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		for i, l := range strings.Split(contents[f], "\n") {
			if match(l) {
				out = append(out, Use{File: f, Line: i + 1})
				break
			}
		}
	}
	return out
}
