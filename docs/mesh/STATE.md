# STATE — read this first every session

**Brief:** `AGENT_MESH_BRIEF.md` (repo root). **Branch:** `mesh/mvp` (nothing pushed). **REVIEW_GATE:** on, passed ("continue" received).

## Current phase
**Phase 5 — verify & hand off.** Phases 1–4 are done. The independent security review is done and its findings are fixed (`SECURITY_REVIEW.md`); a first live Claude envoy run passed. A two-axis code review (standards + spec) is done and its findings are fixed (D-025).

## Done
- Phases 1–3: `RESEARCH.md`, `IDEAS.md`, `PRODUCT.md`, `ARCHITECTURE.md` (§14 lists deviations as built), `THREAT_MODEL.md`, `DECISIONS.md` D-001…D-025.
- Phase 4 (Go, single static binary, cross-compiles to windows/linux/darwin):
  - `internal/identity`, `envelope` (age + Ed25519, hash chain), `pouch` (git refs transport, presence ref), `inbound` (pure quarantined pipeline), `outbound` (+ `secrets`, `policy`), `syncer`, `store`.
  - `surfaces` (detectors, breaking/additive/internal), `design` (ADR index, ranked conflicts), `threads` (initial→ratify), `treaty`, `envoy` (mandate gate, scripted + Claude no-tools brains), `brief`, `guard`, `app`, `mcpserver` (9 pinned tools, incl. `thread_reply`), `cmd/diplomat` (CLI/hooks/MCP).
  - Tests: `go test ./...` all green, including the red-team corpus (`testdata/redteam/cases.json`, 39 cases, mutation-checked), the import-purity test, and `cmd/diplomat/demo_test.go` which runs `scripts/demo.sh` (both scenarios end to end with the real binary).
- Code review 2026-11-25 (D-025): timestamp ordering, strict CLI flags, shared PreToolUse guard, adapter verification, `thread reply`, `trust --all`, intent expiry, breaking drift, `merged` beacons, unrecorded-decision prompt.
- Repo secret guard (D-015) active and tested; `README.md` written (setup, trust, security model, known limitations).

- Second review 2026-12-31 (D-026, D-027): messages are stored before the read position moves and replays are recognised; only confirmed design items reach the envoy. Go tests now run in CI (`.github/workflows/test.yml`), with the race detector.

## Next 3 steps
1. Run `diplomat doctor` on the team's real GitLab project (gitlab.com SaaS verified with a throwaway project; self-managed and push rules are not).
2. Check the hooks inside a real Claude Code session (not done).
3. Human actions: optionally enable GitHub push protection; decide on pushing `mesh/mvp` / opening a PR. (Owner decided to KEEP `AGENT_MESH_BRIEF.md` in the history; note it contains personal context, so revisit if the repo becomes public.)

## Open questions (for the human; none blocking)
- Enable GitHub push protection on `Arturblum/agent-diplomat` (server-side secret block)? Owner-only repo setting.

## Not done / known gaps (also in README "Known limitations")
Sending side can reuse a sequence number if the process dies between the git commit and saving its own chain state (D-026); Git `post-commit` beacon hooks; automatic scheduler install; Codex/Cursor hook integration and envoy adapter; OS keychain; untested on Windows/Linux (compiles); GitLab verified on gitlab.com only (not self-managed, not push rules); live Claude Code hook behaviour unverified (the Claude envoy was live-tested once).
