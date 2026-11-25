// Package guard decides whether an agent's tool call may proceed. It backs the Claude Code
// PreToolUse hook (the taint guard, THREAT_MODEL §4.1): it always denies agents from invoking
// human-only verbs or touching Diplomat's own state, and after peer content has been shown to an
// agent it escalates risky calls to the human.
//
// Hooks are friction, not a sandbox (THREAT_MODEL §6, residual risk 1).
package guard

import (
	"regexp"
	"strings"
)

// Decision values.
const (
	Allow = "allow"
	Ask   = "ask"
	Deny  = "deny"
)

// Verdict is the guard's answer.
type Verdict struct {
	Decision string
	Reason   string
}

// Call describes a tool call.
type Call struct {
	Tool    string // Bash, Edit, Write, ...
	Command string // for Bash
	Path    string // for file tools
	Home    string // DIPLOMAT_HOME, to protect
	Tainted bool   // peer content has been surfaced to this agent
}

var (
	humanVerb = regexp.MustCompile("(?i)(^|[\\s;&|(`$])(\\S*/)?(diplomat(\\.exe)?|cmd/diplomat)\\s+(-\\S+\\s+)*(ratify|reject|trust|pair|policy|quiet|mandate|taint|envoy\\s+enable|design\\s+(confirm|record)|thread\\s+reopen|treaty\\s+write|quarantine)\\b")
	writeOp   = regexp.MustCompile(`(^|[\s;&|(])(rm|mv|cp|tee|chmod|chown|truncate|dd|sed\s+-i|perl\s+-i|ln|touch|install)\b|>`)
	pipeShell = regexp.MustCompile(`(?i)\b(curl|wget|iwr|invoke-webrequest|fetch)\b[^\n]*\|\s*(sh|bash|zsh|dash|iex|pwsh|powershell|python3?|node|perl|ruby)\b`)
	fetcher   = regexp.MustCompile(`(?i)(^|[\s;&|(])(curl|wget|iwr|invoke-webrequest|nc|ncat|netcat|telnet|ftp|scp|sftp)\b`)
	installer = regexp.MustCompile(`(?i)\b(npm|pnpm|yarn|bun|pip3?|pipx|gem|cargo|brew|apt(-get)?|yum|dnf|choco|scoop|winget|dotnet\s+(add|tool)|go\s+(install|get)|nuget)\s+(i|install|add|get|global|tool)?\b`)
	chmodX    = regexp.MustCompile(`(?i)\bchmod\s+(\+x|[0-7]*[1357][0-7]{0,2})\b|\bsudo\b|\bsu\s+-`)
	credPath  = regexp.MustCompile(`(?i)(\.ssh/|\.aws/|\.azure/|\.gcloud|\.kube/|\.gnupg|id_rsa|id_ed25519|\.env\b|\.npmrc|\.pypirc|\.netrc|credentials|\.git-credentials|keychain|login\.keychain|identity\.json)`)
	gitCfg    = regexp.MustCompile(`(?i)\bgit\s+(-c\s+\S+\s+)*(remote\s+(add|set-url)|config\b|push\b)`)
	inlineNet = regexp.MustCompile(`(?i)\b(python3?|node|ruby|perl|php|deno|bun)\b[^\n]*\s(-c|-e|--eval|-r)\b[^\n]*(http|socket|urllib|requests|fetch\(|net\.|open\(|subprocess|os\.system|exec)`)
	sensitive = regexp.MustCompile(`(?i)(^|/)(CLAUDE\.md|AGENTS\.md|GEMINI\.md|\.mcp\.json|\.cursorrules|\.cursor/|\.claude/|\.codex/|\.github/workflows/|\.gitlab-ci\.yml|\.githooks/|\.git/hooks/|\.git/config|Dockerfile|package\.json|\.npmrc)`)
)

// Check returns the verdict for a call.
func Check(c Call) Verdict {
	cmd := c.Command
	if c.Tool == "Bash" || cmd != "" {
		if humanVerb.MatchString(cmd) {
			return Verdict{Deny, "this Diplomat command is human-only (pairing, trust, ratification, policy, mandate, quiet mode). Ask your developer to run it themselves."}
		}
		if mentionsHome(cmd, c.Home) && (writeOp.MatchString(cmd) || credPath.MatchString(cmd)) {
			return Verdict{Deny, "agents may not read or modify Diplomat's own state (keys, trust, policy, audit log)."}
		}
	}
	if c.Path != "" && inHome(c.Path, c.Home) {
		return Verdict{Deny, "agents may not read or modify Diplomat's own state (keys, trust, policy, audit log)."}
	}
	if !c.Tainted {
		return Verdict{Allow, ""}
	}
	const why = "peer content was shown in this session, so this action needs your approval: "
	if c.Tool == "Bash" || cmd != "" {
		switch {
		case pipeShell.MatchString(cmd):
			return Verdict{Ask, why + "it pipes a download into a shell."}
		case fetcher.MatchString(cmd):
			return Verdict{Ask, why + "it fetches from or connects to the network."}
		case installer.MatchString(cmd):
			return Verdict{Ask, why + "it installs software or dependencies."}
		case chmodX.MatchString(cmd):
			return Verdict{Ask, why + "it makes files executable or uses elevated privileges."}
		case credPath.MatchString(cmd):
			return Verdict{Ask, why + "it touches credential or secret files."}
		case inlineNet.MatchString(cmd):
			return Verdict{Ask, why + "it runs inline code that can use the network or start processes."}
		case gitCfg.MatchString(cmd):
			return Verdict{Ask, why + "it changes git remotes or configuration, or pushes."}
		case sensitive.MatchString(cmd) && writeOp.MatchString(cmd):
			return Verdict{Ask, why + "it modifies agent instructions, hooks, CI or build configuration."}
		}
	}
	if c.Path != "" && sensitive.MatchString(strings.ReplaceAll(c.Path, "\\", "/")) {
		return Verdict{Ask, why + "it edits agent instructions, hooks, CI or build configuration."}
	}
	if c.Path != "" && credPath.MatchString(strings.ReplaceAll(c.Path, "\\", "/")) {
		return Verdict{Ask, why + "it touches credential or secret files."}
	}
	return Verdict{Allow, ""}
}

func mentionsHome(cmd, home string) bool {
	l := strings.ToLower(cmd)
	return strings.Contains(l, ".diplomat") || strings.Contains(l, "diplomat_home") || (home != "" && strings.Contains(cmd, home))
}

func inHome(path, home string) bool {
	p := strings.ReplaceAll(path, "\\", "/")
	if strings.Contains(strings.ToLower(p), "/.diplomat/") || strings.HasSuffix(strings.ToLower(p), "/.diplomat") {
		return true
	}
	h := strings.ReplaceAll(home, "\\", "/")
	return h != "" && (p == h || strings.HasPrefix(p, strings.TrimRight(h, "/")+"/"))
}
