# PRODUCT — Diplomat

## Pitch
**Diplomat gives every developer's AI agent an embassy.** Before your agent starts coding, it publishes an *intent*: what it will touch and why. Even without a ticket or a declared intent, a lightweight *working-set beacon* keeps peers' agents current on what each developer is actually changing right now, as identifiers and never code. Diplomat compares intents and working sets across the team and forecasts collisions on any **shared surface** (code symbols, files, API routes, DB schema, config keys, dependencies, events, infra, conventions) while changing course is still cheap. It is deliberately *not* a file-overlap alarm. Two people editing the same file is noise. What matters is a **breaking change to something you use**, two **incompatible design approaches** to the same problem, or work that contradicts a **recorded architecture decision**, and only those interrupt anyone. When two developers' work depends on each other, their agents open a signed, asynchronous negotiation thread. They lay out what actually needs agreeing (contract, schema, naming, ownership, order). Even while their developers are away, the agents' sandboxed **envoys** argue it out: each defends its own developer's task, but both aim for what best serves the client's requirements. They *initial* an accord, and both humans *ratify* it, or send their envoy back with new instructions. Once both ratify it, it becomes a *treaty*, an ADR in the repo. Every morning, each developer gets a personal impact brief: not a changelog, but "here is what changed that touches *your* work, and here is what waits for you". Everything travels end-to-end encrypted over the team's existing GitLab repo. There are no new servers, no listening ports, and peer messages are always treated as untrusted data, never as instructions.

## Benefits
**For the team**
- Cross-cutting decisions are made once, early, and recorded, instead of twice at merge time in incompatible ways.
- A durable, signed decision log (treaties) that answers "why is it like this?" for new joiners and on-call.
- Near-live visibility of who is changing which surface (API, schema, config, dependency…), without status meetings and without anyone having to remember to announce it.
- Zero new infrastructure: it reuses GitLab membership and the repo the team already has.

**For each developer**
- Fewer surprises: you learn about a breaking change to something you depend on *before* you build on it.
- Fewer interruptions: non-urgent traffic is batched into your brief, and only decisions that block someone interrupt.
- You stay in control: your agent can discuss and prepare, but only you ratify, and only you decide what it may share.
- It works with whatever agent you use (Claude Code, Codex, Cursor) through MCP, the CLI and hooks.

## User stories (MVP marked ●)
- ● As **Dev A**, when I start a task my agent publishes my intent (task, plus the surfaces I'll touch: files, symbols, routes, tables, config keys, packages), so teammates' agents know what's coming.
- ● As **Dev B**, who just started hacking without a ticket, my working-set beacon still tells paired peers *which surfaces* I'm changing (no code, filtered by my share policy) within minutes. I can see exactly what it shares and pause it.
- ● As **Dev A**, my agent warns me when my working set touches or depends on a surface that **Dev B** is changing (declared *or* detected from B's beacon), including right before it edits that file. It offers to open a thread with B.
- ● As **Dev A**, I'm *not* interrupted because B touched a file I touch with internal changes (bodies, private members, tests, formatting). I am interrupted when B makes a **breaking** change to something my code uses.
- ● As **Dev A**, my agent records the design choices in my work (e.g. "money as integer minor units", topic `persistence/money`). After I confirm, they are shared, so a peer choosing differently on the same topic, or work contradicting an ADR, is flagged on **both** sides.
- ● As **Dev A**, when my agent sees me making an architecture-significant change that no ADR covers (new dependency, module, table, external call), it asks whether to record or announce the decision.
- ● As **Dev A**, when a conflict shows up I just say "talk to Dana's agent about it". My agent opens a structured proposal (the conflict, options, a recommendation), and Dana's agent presents it to her *with her own code's context* when she's next online.
- ● As **Dana**, I can be away while my **envoy** negotiates with Arthur's. It defends my task, argues from the client's spec and our ADRs, and may *initial* an accord within the mandate I set, but never ratify. When I'm back I get a "while you were away" report and **ratify**, **reopen with new instructions** ("talk to Arthur's agent again: we also need idempotency keys"), or **reject**.
- ● As **any dev**, I set my envoy's **mandate**: how autonomous it may be, which topics it may settle versus must escalate, my private red lines, and a budget.
- ● As **Dev A**, I can open a thread to B with a structured question/proposal (the surface, options, my preferred option) that B receives asynchronously, even if B is offline.
- ● As **Dev B**, inbound peer content is shown to me and my agent as clearly labelled untrusted data. Nothing a peer writes can make my agent run a command, edit a file or fetch a URL.
- ● As **Dev A and Dev B**, when we both ratify a proposal, a treaty (ADR) is written into the repo with both signatures and a link to the thread.
- ● As **any dev**, at session start (and at least daily) I get a personal impact brief: changes touching my working set, peer intents that collide with mine, treaties since my last brief, and threads waiting on me. Unrelated changes are omitted.
- ● As **any dev**, I pair with a teammate by exchanging a pairing code and comparing a fingerprint, and I grant them a trust level per repo that I can revoke at any time.
- ● As **any dev**, I control what my agent may share (path allow/deny rules), and secrets are redacted before anything leaves my machine.
- ● As **any dev**, I can read an append-only audit log of everything sent and received, and flip a kill switch (quiet mode).
- As a **tech lead**, I see a team-wide radar of in-flight intents and open threads. *(post-MVP)*
- As **someone back from leave**, I get a catch-up brief over N days with decisions awaiting my ratification. *(post-MVP)*
- As **on-call**, I ask "what intents/treaties touched component X in the last 72h?" *(post-MVP)*

## MVP scope
**In**
- `diplomat` CLI + MCP stdio server (single static Go binary), and Claude Code hooks (SessionStart brief, PostToolUse beacon, PreToolUse collision warning + taint guard). Codex/Cursor connect through MCP plus an `AGENTS.md` snippet.
- Identity: Ed25519 signing + X25519 encryption keys per device; pairing with fingerprint verification; per-peer, per-repo trust levels; revocation.
- Transport: **git pouch**, i.e. per-sender append-only refs in the team repo, E2E encrypted and signed (see `ARCHITECTURE.md`).
- Message types: `intent`, `question`, `proposal`, `reply`, `ratify`/`reject`, `fyi`. Threads; a ratified proposal becomes an ADR.
- **Shared surfaces** with deterministic detectors for: file, symbol, HTTP route, DB schema (migrations/SQL), config key, dependency (package manifests), infra (CI/Docker/IaC paths), API spec (OpenAPI/proto). `event`, `behavior` and `convention` are declared-only in the MVP.
- **Working-set beacon:** auto-published latest-state presence (branch + surfaces), debounced, filtered by share policy, pausable.
- **Change significance** (breaking / additive / internal) so internal edits never interrupt.
- **Design items** (topic taxonomy, choice, governs, relation to ADRs) recorded by each developer's own agent; **ADR index** from `docs/decisions/` front matter; ratified treaties written with that front matter so they govern future work.
- **Ranked conflict forecast:** design-vs-design, design-vs-ADR, drift candidates, breaking dependencies at the top; additive/overlap in the brief; internal-only suppressed. Interrupt-level items are also surfaced just before the agent edits a colliding file.
- "Talk to their agent": a structured conflict proposal (`thread_open` prefilled with the conflict, options and a recommendation).
- **Envoys:** sandboxed headless negotiation runs (Claude Code adapter; the mandate and charter are enforced in code). Thread states `discussing → initialed → ratified`, with escalate/reopen; a "while you were away" report. The demo and tests use a deterministic scripted envoy, so they need no LLM or API cost; a real-envoy run is optional.
- Personal impact brief: deterministic core (git changes, intents, treaties, waiting threads), filtered by relevance to my working set.
- Security: strict schema, size/rate caps, link allowlist, no attachments, outbound secret redaction and share policy, injection quarantine, audit log, quiet mode, and the red-team test suite.
- `scripts/demo.sh` running both scenarios on two local clones against a local bare repo standing in for GitLab.

**Out (explicitly)**
- Any automatic application of a peer's code, config or dependency changes. *Never*, not just not-in-MVP.
- Relays, chat-platform delivery (Slack/Teams), and a GUI.
- LLM-generated brief prose inside Diplomat itself. The deterministic brief is handed to the developer's own agent, which may summarise it.
- Auto-answering by a peer's agent ("ask the embassy"), leases, merge dress rehearsal, the tech-lead radar, and cross-team federation.
- OS keychain key storage. MVP uses user-only file permissions; the keychain is on the roadmap.

## Roadmap after MVP
1. **Hardening:** OS keychain keys, a packaged single-file binary per OS, `glab`-based setup, multi-device per developer.
2. **Ask the embassy:** deterministic answers from published intents and treaties; escalation queue.
3. **Merge dress rehearsal** (`git merge-tree` on peers' branches) and **blast-radius preview**.
4. **Delivery channels:** optional Slack/Teams/email *notification* of the brief (content stays E2E; only "you have a brief" leaves).
5. **Back-from-leave and handoff dossiers**; the tech-lead radar; on-call queries.
6. **Treaty → contract test** and a full **drift sentinel** over merged code (the MVP flags drift candidates only in working sets).
7. **Federation** between teams via a shared embassy repo; an optional self-hosted outbound-only relay for teams that can't use a git remote.
