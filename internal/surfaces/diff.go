// Package surfaces turns a developer's git changes into typed "surfaces" (things two developers
// can collide on) and classifies each change as breaking / additive / internal.
// Detectors are deterministic regex heuristics over diffs; they are a floor, not a ceiling.
package surfaces

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileDiff is the parsed diff of one file.
type FileDiff struct {
	Path    string
	Status  string // add | remove | modify
	Added   []string
	Removed []string
}

// ParseDiff parses `git diff -U0 --no-color --no-ext-diff --no-renames` output.
func ParseDiff(out string) []FileDiff {
	var files []FileDiff
	var cur *FileDiff
	flush := func() {
		if cur != nil && cur.Path != "" {
			files = append(files, *cur)
		}
	}
	oldPath := ""
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flush()
			cur = &FileDiff{Status: "modify"}
			oldPath = ""
		case cur == nil:
		case strings.HasPrefix(line, "new file mode"):
			cur.Status = "add"
		case strings.HasPrefix(line, "deleted file mode"):
			cur.Status = "remove"
		case strings.HasPrefix(line, "Binary files"):
			cur.Path = "" // ignore binaries
		case strings.HasPrefix(line, "--- "):
			if p := strings.TrimPrefix(line[4:], "a/"); !strings.HasPrefix(line, "--- /dev/null") {
				oldPath = p
			}
		case strings.HasPrefix(line, "+++ "):
			if strings.HasPrefix(line, "+++ /dev/null") {
				cur.Path = oldPath
			} else {
				cur.Path = strings.TrimPrefix(line[4:], "b/")
			}
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			cur.Added = append(cur.Added, line[1:])
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			cur.Removed = append(cur.Removed, line[1:])
		}
	}
	flush()
	return files
}

// Meaningful reports whether a file diff changes anything beyond whitespace and comments.
func Meaningful(f FileDiff) bool {
	norm := func(lines []string) []string {
		var out []string
		for _, l := range lines {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "/*") || strings.HasPrefix(l, "*") || strings.HasPrefix(l, "--") {
				continue
			}
			out = append(out, strings.Join(strings.Fields(l), " "))
		}
		sort.Strings(out)
		return out
	}
	a, r := norm(f.Added), norm(f.Removed)
	if len(a) != len(r) {
		return true
	}
	for i := range a {
		if a[i] != r[i] {
			return true
		}
	}
	return false
}

// untrackedAsAdded reads untracked files as all-added diffs (size-capped, text only).
func untrackedAsAdded(dir string, paths []string) []FileDiff {
	var out []FileDiff
	for _, p := range paths {
		if len(out) >= 200 {
			break
		}
		b, err := os.ReadFile(filepath.Join(dir, p))
		if err != nil || len(b) > 200<<10 || strings.IndexByte(string(b), 0) >= 0 {
			continue
		}
		out = append(out, FileDiff{Path: p, Status: "add", Added: strings.Split(strings.TrimRight(string(b), "\n"), "\n")})
	}
	return out
}
