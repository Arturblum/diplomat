# One-time setup for every clone on Windows (PowerShell). Activates the secret guard.
$ErrorActionPreference = "Stop"
Set-Location (git rev-parse --show-toplevel)
if (-not (Get-Command gitleaks -ErrorAction SilentlyContinue)) {
  Write-Host "gitleaks not found. Install it: scoop install gitleaks  (or winget install Gitleaks.Gitleaks)"; exit 1
}
git config core.hooksPath .githooks
Write-Host "secret guard active: core.hooksPath=$(git config --get core.hooksPath), gitleaks $(gitleaks version)"
gitleaks git . --redact --no-banner --config .gitleaks.toml | Out-Null
if ($LASTEXITCODE -ne 0) { Write-Host "gitleaks found secrets in history - run: gitleaks git . --redact"; exit 1 }
Write-Host "full history scan: no secrets found"
