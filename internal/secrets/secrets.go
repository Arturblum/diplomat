// Package secrets finds and redacts credentials in outgoing text (THREAT_MODEL §4.4).
// Pure string processing; no I/O.
package secrets

import (
	"regexp"
	"sort"
)

type rule struct {
	name string
	re   *regexp.Regexp
}

var rules = []rule{
	{"private-key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[\s\S]*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)},
	{"key-body", regexp.MustCompile(`(?:[A-Za-z0-9+/]{60,76}\n){3,}[A-Za-z0-9+/=]*`)},
	{"long-encoded-blob", regexp.MustCompile(`[A-Za-z0-9+/_\-]{100,}={0,2}`)},
	{"age-secret-key", regexp.MustCompile(`AGE-SECRET-KEY-1[A-Z0-9]{20,}`)},
	{"aws-key", regexp.MustCompile(`\b(AKIA|ASIA|AGPA|AIDA|AROA)[0-9A-Z]{16}\b`)},
	{"github-token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{30,}\b`)},
	{"gitlab-token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{16,}\b`)},
	{"slack-token", regexp.MustCompile(`\bxox[abprs]-[A-Za-z0-9\-]{10,}\b`)},
	{"google-key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{30,}\b`)},
	{"api-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{28,}\b`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_\-]{8,}\.eyJ[A-Za-z0-9_\-]{8,}\.[A-Za-z0-9_\-]{6,}\b`)},
	{"connection-string", regexp.MustCompile(`(?i)\b(AccountKey|SharedAccessKey|Pwd|Password)\s*=\s*[^;\s"']{6,}`)},
	{"url-credentials", regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.\-]*://[^/\s:@]+:[^/\s@]{3,}@`)},
	{"credential-assignment", regexp.MustCompile(`(?i)\b(password|passwd|secret|api[_\-]?key|access[_\-]?token|auth[_\-]?token|client[_\-]?secret)\s*[:=]\s*["']?[^\s"']{8,}`)},
}

// Finding is one redaction.
type Finding struct{ Kind string }

// Redact replaces anything that looks like a credential with [REDACTED:kind] and reports what it found.
func Redact(s string) (string, []Finding) {
	var found []Finding
	for _, r := range rules {
		if r.re.MatchString(s) {
			s = r.re.ReplaceAllString(s, "[REDACTED:"+r.name+"]")
			found = append(found, Finding{r.name})
		}
	}
	return s, found
}

// Kinds returns the sorted, de-duplicated kinds of a finding list.
func Kinds(fs []Finding) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range fs {
		if !seen[f.Kind] {
			seen[f.Kind] = true
			out = append(out, f.Kind)
		}
	}
	sort.Strings(out)
	return out
}
