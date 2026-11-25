#!/usr/bin/env bash
# Shared list of file names that must never be committed, whatever their content.
# Prints offending paths (one per line) read from stdin.
grep -Ei '(^|/)(\.env(\..*)?|.*\.(pem|key|p12|pfx|jks|keystore|ppk|asc|gpg|age|kdbx)|id_(rsa|dsa|ecdsa|ed25519)(\.pub)?|credentials(\.json)?|secrets?\.(json|ya?ml|toml)|appsettings\.[^/]*\.local\.json|\.npmrc|\.pypirc|\.netrc|\.diplomat(/.*)?|\.gitleaksignore)$' \
  | grep -Ev '(^|/)\.env\.example$' || true
