# Decisions (ADR-style, newest last)

Format: **Context · Options · Decision · Why**. Keep each entry short.

## D-001 Product name: "Diplomat"
- **Context:** Brief uses the working name "Agent Mesh"; the repo is `agent-diplomat`.
- **Options:** Agent Mesh; Diplomat; Embassy; Courier.
- **Decision:** **Diplomat** (CLI `diplomat`). Light metaphor where it helps: the encrypted git transport is the *pouch*; pairing is *accreditation*; a recorded agreement is a *treaty* (an ADR). User-facing commands stay plain English.
- **Why:** Matches the repo; diplomacy is the right analogy — agents represent their principals, negotiate, but cannot sign for them. Folder stays `docs/mesh/` as the brief requires.

## D-002 Work on branch `mesh/mvp`, commit at milestones, don't push
- **Context:** Brief asks for milestone commits; repo is fresh on `main`.
- **Decision:** All work on `mesh/mvp`; no pushes (pushing is outside-repo and the user didn't ask).
- **Why:** Keeps `main` clean until the human reviews; nothing irreversible.
