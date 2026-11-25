#!/usr/bin/env bash
# End-to-end demo of both scenarios with the real `diplomat` binary:
#   two developers (arthur, dana), two clones, two DIPLOMAT_HOMEs, one bare repo standing in for GitLab.
# Everything lives in a temp directory OUTSIDE this repository; nothing here touches your own git or home.
# Needs: bash, git, go (to build the binary). On Windows use Git Bash or WSL.
#   KEEP=1 scripts/demo.sh   keeps the temp directory for inspection
set -euo pipefail

REPO="$(cd "$(dirname "$0")/.." && pwd)"
ROOT="$(mktemp -d)"
cleanup() { if [ "${KEEP:-0}" = "1" ]; then echo "kept: $ROOT"; else rm -rf "$ROOT"; fi; }
trap cleanup EXIT

# Hermetic git: ignore the user's global config and hooks.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=demo GIT_AUTHOR_EMAIL=demo@example.invalid GIT_COMMITTER_NAME=demo GIT_COMMITTER_EMAIL=demo@example.invalid
export DIPLOMAT_DEMO=1   # only honoured by binaries built with -tags demo; a real ratify needs an interactive terminal

say()  { printf '\n\033[1;36m== %s\033[0m\n' "$*"; }
note() { printf '\033[2m   %s\033[0m\n' "$*"; }
fail() { printf '\n\033[1;31mDEMO FAILED: %s\033[0m\n' "$*" >&2; exit 1; }
expect()     { grep -qE -- "$2" <<<"$1" || { echo "$1"; fail "expected output to match: $2"; }; }
expect_not() { if grep -qE -- "$2" <<<"$1"; then echo "$1"; fail "output must NOT match: $2"; fi; }

say "Building diplomat"
BIN="$ROOT/diplomat"
(cd "$REPO" && go build -tags demo -o "$BIN" ./cmd/diplomat)   # the demo tag allows unattended ratify; release builds never do

A() { (cd "$ROOT/arthur" && DIPLOMAT_HOME="$ROOT/arthur-home" "$BIN" "$@"); }
B() { (cd "$ROOT/dana"   && DIPLOMAT_HOME="$ROOT/dana-home"   "$BIN" "$@"); }

say "A shared team repository (a bare repo stands in for GitLab)"
git init -q --bare -b main "$ROOT/remote.git"
git init -q -b main "$ROOT/seed"
mkdir -p "$ROOT/seed/docs/decisions" "$ROOT/seed/docs/specs" "$ROOT/seed/src/Payments" "$ROOT/seed/src/Orders"
cat > "$ROOT/seed/docs/decisions/0003-money-as-decimal.md" <<'EOF'
---
id: ADR-0003
title: Money is stored as decimal
status: accepted
topics: [persistence/money]
---
# ADR-0003: Money is stored as decimal
EOF
cat > "$ROOT/seed/docs/specs/payments.md" <<'EOF'
# Client payments specification
All monetary amounts are exchanged with the client as integer minor units (ISO 4217 exponent).
EOF
cat > "$ROOT/seed/src/Payments/IPaymentGateway.cs" <<'EOF'
namespace Payments;
public interface IPaymentGateway
{
    Task Charge(string orderId, decimal amount);
    Task Refund(string orderId);
}
EOF
cat > "$ROOT/seed/src/Orders/OrderService.cs" <<'EOF'
using Payments;
public class OrderService
{
    private readonly IPaymentGateway _gateway;
    public async Task Cancel(string orderId)
    {
        await _gateway.Refund(orderId);
    }
}
EOF
cat > "$ROOT/seed/src/Orders/OrderReport.cs" <<'EOF'
public class OrderReport
{
    public string Render(string orderId)
    {
        return "report " + orderId;
    }
}
EOF
git -C "$ROOT/seed" add -A
git -C "$ROOT/seed" commit -q -m "initial"
git -C "$ROOT/seed" remote add origin "$ROOT/remote.git"
git -C "$ROOT/seed" push -q origin main
git clone -q "$ROOT/remote.git" "$ROOT/arthur"
git clone -q "$ROOT/remote.git" "$ROOT/dana"

say "Two developers, two identities"
A init --name arthur >/dev/null
B init --name dana   >/dev/null
A_INV="$(A whoami | awk '/^invite:/{print $2}')"; A_FP="$(A whoami | awk '/^fingerprint:/{print $2}')"
B_INV="$(B whoami | awk '/^invite:/{print $2}')"; B_FP="$(B whoami | awk '/^fingerprint:/{print $2}')"
note "arthur's fingerprint: $A_FP"
note "dana's fingerprint:   $B_FP   (in real life they read these to each other aloud)"

say "Pairing: each side verifies the other's fingerprint; wrong fingerprints are refused"
if A pair accept "$B_INV" --fingerprint "0000-0000-0000-0000-0000" >/dev/null 2>&1; then fail "pairing succeeded with a wrong fingerprint"; fi
note "wrong fingerprint refused, as it must be"
A pair accept "$B_INV" --fingerprint "$B_FP" --trust negotiate
B pair accept "$A_INV" --fingerprint "$A_FP" --trust negotiate

say "Dana starts work: a breaking interface change, an internal edit, a migration, and a design decision"
git -C "$ROOT/dana" checkout -q -b feat/refund
sed -i.bak 's/Task Refund(string orderId);/Task Refund(string orderId, long amountMinor);/' "$ROOT/dana/src/Payments/IPaymentGateway.cs"
sed -i.bak 's/return "report " + orderId;/return $"Report for {orderId}";/' "$ROOT/dana/src/Orders/OrderReport.cs"
rm -f "$ROOT"/dana/src/*/*.bak
mkdir -p "$ROOT/dana/db/migrations"
echo "ALTER TABLE orders ADD COLUMN currency TEXT;" > "$ROOT/dana/db/migrations/0005_add_currency.sql"
B design record --topic persistence/money --choice "integer minor units" --status adopting \
  --contradicts ADR-0003 --rationale "The client spec requires minor units" >/dev/null
B beacon now
note "Dana never opened a ticket: her beacon told teammates which surfaces she is changing (identifiers only, no code)"

say "Arthur starts work that uses Dana's interface, and edits the same report file"
git -C "$ROOT/arthur" checkout -q -b feat/orders
sed -i.bak 's/await _gateway.Refund(orderId);/await _gateway.Refund(orderId);\n        \/\/ audit/' "$ROOT/arthur/src/Orders/OrderService.cs"
sed -i.bak 's/return "report " + orderId;/return "Report: " + orderId;/' "$ROOT/arthur/src/Orders/OrderReport.cs"
rm -f "$ROOT"/arthur/src/*/*.bak
A design record --topic persistence/money --choice "decimal" --status adopting --follows ADR-0003 >/dev/null

say "SCENARIO 2: Arthur's personal impact brief (generated from real git changes + Dana's published work)"
A sync >/dev/null
BRIEF="$(A brief --keep)"
echo "$BRIEF"
expect     "$BRIEF" 'breaking-dependency'
expect     "$BRIEF" 'IPaymentGateway.Refund'
expect     "$BRIEF" 'OrderService.cs:7'
expect     "$BRIEF" 'design-vs-design'
expect     "$BRIEF" 'UNTRUSTED PEER CONTENT'
expect_not "$BRIEF" 'OrderReport.cs'
note "flagged: Dana's breaking change to something Arthur calls, and the design conflict."
note "ignored: the same-file edit to OrderReport.cs (internal changes only)."

say "Both set a mandate for their envoys (private; enforced in code, not in a prompt)"
A mandate set --autonomy initial --negotiate "persistence/*" --escalate none >/dev/null
B mandate set --autonomy initial --negotiate "persistence/*" --escalate none >/dev/null
note "default mandates escalate persistence/* to the human; here both explicitly allow this topic"

say "SCENARIO 1: Arthur's agent opens a negotiation thread with Dana's agent"
A thread open --with dana --topic persistence/money --adr ADR-0003 --recommend minor-units \
  --question "How should we represent money in the Orders API?" \
  --option "decimal=decimal|Matches ADR-0003 and the existing code." \
  --option "minor-units=integer minor units|Matches the client's payments specification."
TID="$(A thread list | awk 'NR==1{print $1}')"

say "Both humans are away. Only the envoys run (each defends its developer, argues from spec and ADRs)"
A envoy run --brain scripted
B envoy run --brain scripted
A envoy run --brain scripted
B envoy run --brain scripted
A sync >/dev/null
LIST_A="$(A thread list)"; LIST_B="$(B thread list)"
echo "arthur: $LIST_A"; echo "dana:   $LIST_B"
expect "$LIST_A" 'initialed'
expect "$LIST_B" 'initialed'
expect "$LIST_A" 'waits for your ratification'

say "Dana returns: what her envoy did while she was away (nothing is binding yet)"
B sync >/dev/null
B brief --keep | sed -n '1,25p'
B thread show "$TID" | sed -n '1,40p'
if A treaty write "$TID" >/dev/null 2>&1; then fail "a treaty was written from an accord no human ratified"; fi
note "treaty refused: an initialed accord is not binding"

say "Agents cannot ratify. The PreToolUse hook denies it; only a human at a terminal can"
HOOK_IN='{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"diplomat ratify '"${TID:0:12}"'"},"cwd":"'"$ROOT"'/dana"}'
DENY="$(cd "$ROOT/dana" && DIPLOMAT_HOME="$ROOT/dana-home" "$BIN" hook pre-tool-use <<<"$HOOK_IN")"
expect "$DENY" '"permissionDecision":"deny"'
note "denied: $(grep -oE 'human-only[^"]*' <<<"$DENY" | head -1)"
if (cd "$ROOT/dana" && DIPLOMAT_HOME="$ROOT/dana-home" DIPLOMAT_DEMO=0 "$BIN" ratify "$TID" </dev/null >/dev/null 2>&1); then fail "ratify worked without a terminal"; fi
note "and without an interactive terminal the CLI refuses too"

say "Both humans ratify"
A ratify "$TID" | tail -1
B ratify "$TID" | tail -1
A sync >/dev/null; B sync >/dev/null
expect "$(A thread list)" 'ratified'
expect "$(B thread list)" 'ratified'

say "The agreement is recorded as a treaty (an ADR) that supersedes ADR-0003"
A treaty write "$TID" --supersedes ADR-0003 --topic persistence/money
TREATY="$(ls "$ROOT"/arthur/docs/decisions/0004-*.md)"
cat "$TREATY"
expect "$(cat "$TREATY")" 'supersedes: \[ADR-0003\]'
expect "$(cat "$TREATY")" 'status: accepted'
git -C "$ROOT/arthur" checkout -q main
git -C "$ROOT/arthur" add docs/decisions
git -C "$ROOT/arthur" commit -q -m "ADR-0004: money as integer minor units (ratified by arthur and dana)"
git -C "$ROOT/arthur" push -q origin main
note "Diplomat never commits it: it goes through the normal merge request. (Pushed here to main for the demo.)"

say "Dana fetches main: the treaty shows up in her next brief"
git -C "$ROOT/dana" fetch -q origin
TREATY_BRIEF="$(B brief)"
echo "$TREATY_BRIEF" | grep -B1 -A3 'New decisions'
expect "$TREATY_BRIEF" 'docs/decisions/0004-integer-minor-units.md'

say "Security: a secret typed into a message never leaves the machine"
SECRET="AKI""A$(printf 'Q%.0s' $(seq 16))"   # built at runtime: no secret-shaped literal in this file
git -C "$ROOT/arthur" checkout -q feat/orders
A intent --task "debug payments with key $SECRET" --summary "token in use" | tee "$ROOT/intent.out"
expect "$(cat "$ROOT/intent.out")" 'redacted=\[aws-key\]'
B sync >/dev/null
INBOX="$(B inbox)"
expect_not "$INBOX" "$SECRET"
expect     "$INBOX" 'REDACTED:aws-key'
note "Dana received the intent with the key redacted"

say "Security: a malicious peer message is quarantined, never shown to an agent (full red-team suite below)"
(cd "$REPO" && go test -count=1 -run 'TestRedTeamCorpus|TestEnvelopeLevelAttacks|TestRateCap|TestPipelineIsPure' ./internal/inbound/ 2>&1 | tail -3)

say "Audit logs are hash-chained and verifiable"
A audit verify
B audit verify

printf '\n\033[1;32mDEMO OK: both scenarios ran end to end.\033[0m\n'
