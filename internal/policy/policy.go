// Package policy holds the developer-controlled share policy and glob matching.
package policy

import (
	"regexp"
	"strings"
	"sync"
)

// Share is what a developer lets their agent talk about with peers, plus local caps.
type Share struct {
	AllowPaths      []string `json:"allowPaths,omitempty"`      // if non-empty, only these paths may be referenced
	DenyPaths       []string `json:"denyPaths"`                 // never referenced or shared
	DenyWords       []string `json:"denyWords,omitempty"`       // topics that block a send
	PrivateBranches []string `json:"privateBranches"`           // branches never broadcast
	URLHosts        []string `json:"urlHosts,omitempty"`        // link allowlist
	MaxPerPeerDay   int      `json:"maxPerPeerDay"`             // inbound cap per peer per 24h
	MaxPerThreadDay int      `json:"maxPerThreadDay"`           // inbound cap per thread per 24h
	ShareExploring  bool     `json:"shareExploring"`            // share design items with status "exploring"
	ConfirmedTopics []string `json:"confirmedTopics,omitempty"` // topics whose design items the human confirmed
}

// Default returns the conservative defaults from THREAT_MODEL §4.4.
func Default() Share {
	return Share{
		DenyPaths:       []string{"**/.env", "**/.env.*", "**/secrets/**", "**/*.pem", "**/*.key", "**/*.pfx", "**/*.p12", "**/id_rsa*", "**/id_ed25519*", "**/.npmrc", "**/.netrc", "**/credentials*", "**/.git-credentials", "**/*.tfstate", "**/*.tfstate.backup", "**/*.tfvars", "**/.pgpass", "**/.docker/config.json", "**/*.kdbx", "**/*.keystore", "**/*.jks", "**/.pypirc", "**/*.ppk"},
		PrivateBranches: []string{"spike/*", "private/*"},
		MaxPerPeerDay:   300,
		MaxPerThreadDay: 80,
	}
}

var (
	cache   = map[string]*regexp.Regexp{}
	cacheMu sync.Mutex
)

// Glob converts a pattern with `*` (no slash), `**` (any depth) and `?` into a regexp.
func Glob(pattern string) *regexp.Regexp {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if re, ok := cache[pattern]; ok {
		return re
	}
	var b strings.Builder
	b.WriteString("(?i)^")
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' { // "**/" matches zero or more directories
					i++
					b.WriteString("(?:.*/)?")
				} else {
					b.WriteString(".*")
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	re := regexp.MustCompile(b.String())
	cache[pattern] = re
	return re
}

// Match reports whether name matches any pattern.
func Match(patterns []string, name string) bool {
	for _, p := range patterns {
		if Glob(p).MatchString(name) {
			return true
		}
	}
	return false
}

// PathAllowed applies deny first, then the optional allow list.
func (s Share) PathAllowed(path string) bool {
	path = strings.TrimPrefix(path, "./")
	if Match(s.DenyPaths, path) {
		return false
	}
	if len(s.AllowPaths) > 0 && !Match(s.AllowPaths, path) {
		return false
	}
	return true
}

// BranchPrivate reports whether a branch must never be broadcast.
func (s Share) BranchPrivate(branch string) bool { return Match(s.PrivateBranches, branch) }

// DeniedWord returns the first deny word found in text (case-insensitive), if any.
func (s Share) DeniedWord(text string) (string, bool) {
	lt := strings.ToLower(text)
	for _, w := range s.DenyWords {
		if w != "" && strings.Contains(lt, strings.ToLower(w)) {
			return w, true
		}
	}
	return "", false
}
