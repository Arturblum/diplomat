#!/usr/bin/env bash
# Claude Code PreToolUse guard for this repo's secret protection.
# - denies any attempt to bypass or disable git hooks / the secret scanner
# - denies git commit/push while the repo's hooks are not active
# - asks the human before an agent edits the guard itself
input="$(cat)"
tool="$(printf '%s' "$input" | jq -r '.tool_name // empty' 2>/dev/null)"
cmd="$(printf '%s' "$input" | jq -r '.tool_input.command // empty' 2>/dev/null)"
path="$(printf '%s' "$input" | jq -r '.tool_input.file_path // .tool_input.notebook_path // empty' 2>/dev/null)"
root="${CLAUDE_PROJECT_DIR:-$(git rev-parse --show-toplevel 2>/dev/null)}"

decide() { # $1 = deny|ask, $2 = reason
  jq -n --arg d "$1" --arg r "SECRET GUARD: $2" \
    '{hookSpecificOutput:{hookEventName:"PreToolUse",permissionDecision:$d,permissionDecisionReason:$r}}'
  exit 0
}

if [ "$tool" = "Bash" ] && [ -n "$cmd" ]; then
  if printf '%s' "$cmd" | grep -Eq -- '--no-verify|core\.hooks[Pp]ath|gitleaks[:]allow|\.gitleaksignore|GIT_HOOKS|HUSKY=0|SKIP=.*gitleaks'; then
    decide deny "bypassing or reconfiguring git hooks / the secret scanner is forbidden in this repo (see AGENTS.md)."
  fi
  if printf '%s' "$cmd" | grep -Eq 'git[^|;&]*[[:space:]]commit[^|;&]*[[:space:]]-[^-[:space:]]*n'; then
    decide deny "'git commit -n' skips the secret-scanning hook and is forbidden."
  fi
  if printf '%s' "$cmd" | grep -Eq '(^|[^[:alnum:]_-])git[^|;&]*[[:space:]](commit|push)([[:space:]]|$)'; then
    hp="$(git -C "$root" config --get core.hooksPath 2>/dev/null)"
    if [ "$hp" != ".githooks" ]; then
      decide deny "the repo's secret-scanning git hooks are not active (core.hooksPath='$hp'). Ask the human to run scripts/setup-dev.sh first."
    fi
    command -v gitleaks >/dev/null 2>&1 || decide deny "gitleaks is not installed; commits/pushes are blocked until it is."
  fi
fi

if [ -n "$path" ]; then
  case "$path" in
    */.githooks/*|*/.gitleaks.toml|*/.gitleaksignore|*/.claude/hooks/*|*/.claude/settings.json|*/.claude/settings.local.json|*/.github/workflows/secret-scan.yml)
      decide ask "this edits the secret guard itself ($path). The human must approve." ;;
  esac
fi
exit 0
