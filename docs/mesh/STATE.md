# STATE — read this first every session

**Brief:** `AGENT_MESH_BRIEF.md` (repo root). **Branch:** `mesh/mvp` (nothing pushed). **REVIEW_GATE:** on, passed ("continue" received).

## Current phase
**Phase 5 — verify & hand off.** Phases 1–4 are done. The independent security review is done and its findings are fixed (`SECURITY_REVIEW.md`); a first live Claude envoy run passed.

## Done
- Phases 1–3: `RESEARCH.md`, `IDEAS.md`, `PRODUCT.md`, `ARCHITECTURE.md` (§14 lists deviations as built), `THREAT_MODEL.md`, `DECISIONS.md` D-001…D-022.
- Phase 4 (Go, single static binary, cross-compiles to windows/linux/darwin):
  - `internal/identity`, `envelope` (age + Ed25519, hash chain), `pouch` (git refs transport, presence ref), `inbound` (pure quarantined pipeline), `outbound` (+ `secrets`, `policy`), `syncer`, `store`.
  - `surfaces` (detectors, breaking/additive/internal), `design` (ADR index, ranked conflicts), `threads` (initial→ratify), `treaty`, `envoy` (mandate gate, scripted + Claude no-tools brains), `brief`, `guard`, `app`, `mcpserver` (8 pinned tools), `cmd/diplomat` (CLI/hooks/MCP).
  - Tests: `go test ./...` all green, including the red-team corpus (`testdata/redteam/cases.json`, 39 cases, mutation-checked), the import-purity test, and `cmd/diplomat/demo_test.go` which runs `scripts/demo.sh` (both scenarios end to end with the real binary).
- Repo secret guard (D-015) active and tested; `README.md` written (setup, trust, security model, known limitations).

## Next 3 steps
1. Probe a real GitLab with `diplomat doctor` (glab is logged in to gitlab.com; waiting for the owner's OK to create and delete a private throwaway project).
2. Check the hooks inside a real Claude Code session (not done).
3. Human actions: drop `AGENT_MESH_BRIEF.md` (contains personal context) from history before any push; optionally enable GitHub push protection; decide on pushing `mesh/mvp` / opening a PR.

## Open questions (for the human; none blocking)
- Can we probe a real GitLab project for custom-ref support (`refs/diplomat/*`) and push rules? Fallback exists (`--remote-prefix refs/heads/diplomat`) but is unproven.
- Enable GitHub push protection on `Arturblum/agent-diplomat` (server-side secret block)? Owner-only repo setting.
- OK to create a private throwaway project on gitlab.com (via the already-logged-in `glab`) to run `diplomat doctor`, then delete it?

## Not done / known gaps (also in README "Known limitations")
Git `post-commit` beacon hooks; automatic scheduler install; Codex/Cursor hook integration and envoy adapter; OS keychain; untested on Windows/Linux (compiles); GitLab custom refs unverified; live Claude Code hook behaviour unverified (the Claude envoy was live-tested once).
