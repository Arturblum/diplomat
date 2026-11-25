# STATE — read this first every session

**Brief:** `AGENT_MESH_BRIEF.md` (repo root). **Branch:** `mesh/mvp`. **REVIEW_GATE:** on.

## Current phase
**Review gate after Phase 3 — waiting for the human to say "continue".**

## Done
- Phase 1: `RESEARCH.md` (A tools, B personal agents, C transports, D build-vs-buy → compose on git).
- Phase 2: `IDEAS.md` (24 ideas, scored), `PRODUCT.md` (pitch, stories, MVP scope, roadmap).
- Phase 3: `ARCHITECTURE.md`, `THREAT_MODEL.md`, `DECISIONS.md` D-001…D-010.
- Verified: .NET 10 + NSec 26.4 (Ed25519/X25519/XChaCha20) + ModelContextProtocol 2.4.0 restore and run on this Mac.

## Next 3 steps (after "continue")
1. Scaffold `src/Diplomat.Core`, `src/Diplomat.Cli`, `tests/Diplomat.Tests`; implement keys/cards + envelope encrypt/sign/verify with tests.
2. Git pouch transport (plumbing write, fetch, seq/prev chain) + inbound pipeline (schema, trust gate, sanitise, quarantine) + red-team corpus.
3. Threads/ratify/treaty, collision forecast, brief, MCP server, hooks, then `scripts/demo.sh` (bare repo + two clones + two homes).

## Open questions (for the human; none blocking)
- Can we probe our real GitLab instance for custom-ref support (`refs/diplomat/*`) and push rules? Needs a test project. Fallback is designed (D-004).
- OK to target a .NET SDK install on teammates' machines (`dotnet tool`), or should the MVP ship self-contained binaries?
