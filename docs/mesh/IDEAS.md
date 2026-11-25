# IDEAS — diverge, score, converge

Technique labels: **[combo]** combining Phase-1 concepts · **[analogy]** · **[inversion]** · **[persp:X]** perspective of X. ★ = bold / unusual.

Scores 1–5 (higher is better everywhere): **T** team value · **I** individual value · **E** ease (5 = cheap to build) · **S** safety (5 = low security risk) · **U** uniqueness. **Σ** = sum.

| # | Idea | Technique | T | I | E | S | U | Σ |
|---|------|-----------|---|---|---|---|---|---|
| 1 | **Intent broadcast.** Before coding, the agent publishes a signed *intent* (task, branch, paths and contracts it will touch, expected change, ETA). Peers learn what's coming, not what already happened. | [inversion] | 5 | 4 | 4 | 4 | 3 | 20 |
| 2 | **Contract radar (collision forecast).** A live registry of the contracts/interfaces each dev is touching. Two intents on the same contract, or my working set referencing a symbol a peer is changing, raises a forecast *before* code diverges. | [analogy: air-traffic control] | 5 | 4 | 3 | 4 | 4 | 20 |
| 3 | **Negotiation threads that end in a treaty.** Typed async threads (question → proposal → counter → decision). A decision both humans ratify becomes an ADR in the repo, signed by both. | [analogy: diplomatic negotiation] | 5 | 4 | 3 | 3 | 4 | 19 |
| 4 | **Personal impact brief.** A daily brief relative to *my* current work: what changed that I depend on, what I must adapt, which decisions wait for me. Everything else is ignored. | brief seed | 3 | 5 | 3 | 4 | 4 | 19 |
| 5 | **Ask the embassy, not the ambassador.** Ask a peer's agent before interrupting the peer. It answers *only* from what the peer has published (intents, treaties, ownership), deterministically, and escalates anything else to the human asynchronously. | [combo: OpenClaw gateway + intents] | 4 | 4 | 3 | 3 | 4 | 18 |
| 6 | **Soft leases on contracts.** Time-boxed, advisory claims ("I'm changing `IPaymentGateway` until Thu"). They warn, never block. | [combo: MCP Agent Mail file leases + intents] | 4 | 3 | 4 | 4 | 2 | 17 |
| 7 | **Wire desk.** Significant events (a contract changed, a treaty ratified, an intent abandoned) go on a team "wire" with slugs. Each brief pulls only the relevant wires. | [analogy: newsroom wire service] | 4 | 3 | 3 | 4 | 3 | 17 |
| 8 | **Back-from-vacation catch-up.** A brief over N days, ranked by what I own or depend on, plus decisions taken in my absence that need my ratification. | [persp: back from vacation] | 3 | 5 | 4 | 4 | 3 | 19 |
| 9 | **Leave handoff dossier.** On leave, my agent compiles open threads, intents and pending decisions, and delegates my "embassy" to a named teammate with scoped, expiring trust. | [persp: person going on leave] | 4 | 3 | 3 | 3 | 3 | 16 |
| 10 | **New-joiner treaty tour.** The history of ratified treaties, who owns what, and live intents, compiled as an onboarding brief. | [persp: new joiner] | 3 | 4 | 4 | 5 | 3 | 19 |
| 11 | **On-call radar.** During an incident, ask "which intents/treaties touched component X in the last 72h?" → "Bob's agent changed retry policy yesterday, treaty T-14". | [persp: on-call] | 4 | 3 | 3 | 4 | 4 | 18 |
| 12 | **Ship's logbook.** An append-only, signed log per repo: every decision links to its thread, its participants and the commits that implemented it, so "why is it like this?" has an answer. | [analogy: ship's logbook] | 4 | 3 | 4 | 5 | 3 | 19 |
| 13 | ★ **Contract order book.** Needs ("I need `currency` on Payment") are *bids*; planned changes are *asks*. A matching engine pairs them, so three devs needing the same API change get one coordinated change instead of three. | [analogy: stock-exchange order book] | 4 | 3 | 2 | 4 | 5 | 18 |
| 14 | ★ **Treaty drift sentinel.** Checks merged code against ratified treaties and flags violations ("treaty T-7: amounts in minor units; this MR uses `decimal`"). | [combo: Hermes learning loop + git log + ADRs] | 5 | 3 | 2 | 4 | 5 | 19 |
| 15 | ★ **Merge dress rehearsal.** Combines peers' in-progress branches locally with `git merge-tree` (no checkout, no execution) to forecast textual conflicts days before merge time. | [combo: git transport + intents] | 4 | 4 | 3 | 4 | 4 | 19 |
| 16 | **Auto-standup.** Derived from intents, commits and threads; posted to chat or a file. | seed | 4 | 3 | 4 | 4 | 2 | 17 |
| 17 | **Learning attaché.** The agent learns each peer's negotiation preferences and team protocols (e.g. "Dana wants schema changes as proposals with a migration plan") into local memory that the human reviews periodically. | [combo: Hermes learning loop + Grok layered memory] | 3 | 4 | 3 | 3 | 4 | 17 |
| 18 | **Attention budget.** Non-urgent peer traffic is batched into the brief; only a decision that blocks someone interrupts. Per-peer rate limits double as attention protection. | [persp: individual dev] | 3 | 5 | 4 | 5 | 3 | 20 |
| 19 | **Blast-radius preview.** Before I change a contract, my agent shows whose intents and work depend on it and drafts the heads-up for me to send. | [inversion: notify before, not after] | 5 | 4 | 3 | 4 | 4 | 20 |
| 20 | ★ **Quarantine court.** Inbound messages that trip injection heuristics are held, never shown to the agent; the human sees the verdict and evidence. Confirmed patterns become local detectors. | [analogy: customs/quarantine] | 3 | 3 | 3 | 5 | 4 | 18 |
| 21 | ★ **Shadow cabinet.** Before a treaty is ratified, a tool-less local model critiques it: risks, missing migration, who else is affected. | [analogy: opposition shadow cabinet] | 3 | 3 | 3 | 4 | 4 | 17 |
| 22 | ★ **Treaty → contract test.** A ratified schema/contract decision compiles into a contract test (e.g. a JSON-schema or interface snapshot), so the treaty is enforced by CI, not memory. | [inversion: decisions as code] | 5 | 3 | 2 | 4 | 5 | 19 |
| 23 | ★ **Inter-team federation.** Two teams on different repos exchange treaties via a shared "embassy repo"; the same protocol works across team boundaries. | [analogy: embassies between states] | 5 | 3 | 2 | 3 | 4 | 17 |
| 24 | **Quiet mode / kill switch.** One command stops all inbound surfacing and outbound sending; a second one revokes all peer trust. | [persp: security-conscious dev] | 3 | 4 | 5 | 5 | 2 | 19 |

## Converge

**Concept chosen:** *Diplomat*: every developer's agent gets an **embassy**. It publishes intents (1), forecasts collisions on shared contracts (2, 19), negotiates in signed async threads that end in human-ratified **treaties** (3, 12), and gives its own developer a **personal impact brief** (4, 8, 18). Everything travels as encrypted, signed "pouches" over the team's existing git host. Security (20, 24) is part of the core, not an add-on.

Why this cluster: the five highest-Σ ideas (1, 2, 18, 19, 3/4) all reinforce one loop, **intent → forecast → negotiate → ratify → brief**, and one data model (intent, thread, treaty) feeds all of them. The bold ideas (13, 14, 15, 22, 23) are natural extensions of that data model, so they go on the roadmap rather than into the MVP.

See `PRODUCT.md` for pitch, stories, MVP scope and roadmap.

## Added during review
| # | Idea | Technique | T | I | E | S | U | Σ |
|---|------|-----------|---|---|---|---|---|---|
| 25 | **Envoy with a mandate.** A sandboxed negotiator per developer that argues while they're away, within private instructions and red lines; it *initials*, the human *ratifies*. | [analogy: ambassador's instructions; combo: Hermes narrow-toolset cron sessions] | 5 | 5 | 2 | 3 | 5 | 20 |
| 26 | **Design items + ADR governance.** Agents record the design choices in their own developer's work; ADRs declare what they govern; conflicts are ranked by meaning, not file overlap. | [persp: architect / tech lead] | 5 | 4 | 3 | 4 | 4 | 20 |
