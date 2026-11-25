# STATE — read this first every session

**Brief:** `AGENT_MESH_BRIEF.md` (repo root). **Branch:** `mesh/mvp`. **REVIEW_GATE:** on.

## Current phase
**Review gate after Phase 3. Waiting for the human to say "continue".** Owner feedback from three review rounds is folded in (D-011…D-018).

## Done
- Phase 1: `RESEARCH.md` (A tools, B personal agents, C transports, D build-vs-buy → compose on git).
- Phase 2: `IDEAS.md` (24 ideas, scored), `PRODUCT.md` (pitch, stories, MVP scope, roadmap).
- Phase 3: `ARCHITECTURE.md`, `THREAT_MODEL.md`, `DECISIONS.md` D-001…D-018.
- Review round 1: stack switched to **Go** + age (D-011/D-012); "contracts" generalised to **shared surfaces** (D-013); **working-set beacon** for ticketless live awareness (D-014).
- Review round 2: **conflicts ranked by meaning** (breaking/additive/internal; internal suppressed) and **design decisions first-class** (design items, topic taxonomy, ADR index with `governs`, design-vs-design / design-vs-ADR / drift; "talk to their agent" proposals). See ARCHITECTURE §7, D-016/D-017.
- Review round 3: **envoys** negotiate while developers are away (sandboxed headless agent, mandate, charter ranked on client spec); agents *initial*, humans *ratify*; "while you were away" report; reopen with instructions. See ARCHITECTURE §8, THREAT_MODEL §4.8, D-018.
- Repo **secret guard** live and tested (D-015): `.githooks/` (gitleaks, fail closed), `.claude/hooks/git-guard.sh`, CI scan, `AGENTS.md` rules. Every clone runs `scripts/setup-dev.sh` once.
- Verified: Go 1.27 resolves `filippo.io/age` v1.3.2 and `modelcontextprotocol/go-sdk` v1.8.0. This dev Mac is Intel x86_64.

## Next 3 steps (after "continue")
1. `go mod init`; `internal/identity` + `internal/envelope` (age + Ed25519, canonical header, seq/prev) with tests.
2. `internal/pouch` (git plumbing write/fetch, presence ref) + `internal/pipeline` (schema, trust gate, sanitiser, quarantine, outbound redaction) + red-team corpus (fake secrets built at runtime).
3. `internal/surfaces` (detectors + significance) + `internal/design` (items, topics.yml, ADR index, ranked conflicts), beacon, threads/ratify/treaty, brief, MCP server, hooks, then `scripts/demo.sh` (bare repo + two clones + two homes in `mktemp -d`).
   - Envoys: `internal/envoy` (state machine, mandate gate, charter, Claude adapter, deterministic scripted envoy for demo and tests).
   - Demo 1 must show a **design conflict** (A: money as `decimal` per ADR-0003 vs B's design item "integer minor units") → "talk to B's agent" proposal → scripted envoys negotiate while both are "away" and initial → "while you were away" report → both ratify → treaty superseding ADR-0003.
   - Demo 2 brief must flag B's **breaking** change to a symbol A uses plus the design conflict, and **ignore** B's internal-only edit to a file A also touches.

## Open questions (for the human; none blocking)
- Can we probe our real GitLab for custom-ref support (`refs/diplomat/*`) and push rules? Needs a test project. Fallback designed (D-004).
- Enable GitHub push protection on `Arturblum/agent-diplomat` (server-side secret block)? It's a repo setting only the owner should change.
