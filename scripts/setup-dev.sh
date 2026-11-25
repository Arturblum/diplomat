#!/usr/bin/env bash
# One-time setup for every clone (macOS/Linux; on Windows use setup-dev.ps1 or Git Bash).
# Activates the secret guard. Git cannot enable hooks automatically on clone, so this step is required.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
if ! command -v gitleaks >/dev/null 2>&1; then
  echo "gitleaks not found. Install it first:"
  echo "  macOS:   brew install gitleaks"
  echo "  Linux:   https://github.com/gitleaks/gitleaks/releases (pin a version)"
  echo "  Windows: scoop install gitleaks   (or winget install Gitleaks.Gitleaks)"
  exit 1
fi
git config core.hooksPath .githooks
chmod +x .githooks/* .claude/hooks/* 2>/dev/null || true
echo "✔ secret guard active: core.hooksPath=$(git config --get core.hooksPath), gitleaks $(gitleaks version)"
gitleaks git . --redact --no-banner --config .gitleaks.toml >/dev/null 2>&1 \
  && echo "✔ full history scan: no secrets found" \
  || { echo "✖ gitleaks found secrets in history — run: gitleaks git . --redact"; exit 1; }
