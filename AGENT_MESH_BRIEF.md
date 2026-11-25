# Build Brief: a communication layer between developers' AI agents

> Working name: **Agent Mesh**. Rename it if you come up with something better.
> You are the lead engineer and product owner on this. Read the whole brief before you do anything.

---

## 0. Operating mode (read first, follow throughout)

- **You work autonomously.** I may be away for hours. Don't stop to ask me things you can decide yourself. Make the call, log it in `DECISIONS.md`, and keep going.
- **Ask me only for:** things that cost money, accounts or credentials you don't have, and actions outside this repo that can't be undone.
- **One planned checkpoint.** `REVIEW_GATE = on`. When Phase 3 is finished, stop and give me a summary of at most 15 lines: the chosen concept, the architecture, the transport, the top 5 security decisions, and what you will build first. Then wait for "continue". (If I set `REVIEW_GATE = off`, keep going without stopping.)
- **The work will span several sessions and usage windows.** Make it resumable:
  - Keep all planning docs in `docs/mesh/`. Keep `docs/mesh/STATE.md` updated at every milestone with the current phase, what's done, the exact next 3 steps, and open questions.
  - **At the start of every session, read `STATE.md` first** and continue from there. Don't redo finished work.
  - Commit at every milestone with clear messages, so an interrupted session loses at most one step.
- **Deliverable files** (in `docs/mesh/`): `STATE.md`, `RESEARCH.md`, `IDEAS.md`, `PRODUCT.md`, `ARCHITECTURE.md`, `THREAT_MODEL.md`, `DECISIONS.md` (short ADR-style entries: context, options, decision, why), plus the code and a `README.md` at the repo root.

---

## 1. Context

- I'm a backend developer: .NET/C#, Azure, LLM integration. I work on a MacBook (Apple Silicon). Teammates may be on Windows or Linux, so whatever runs on dev machines must be cross-platform.
- Our repos are on **GitLab**. Don't assume GitHub-only features.
- Developers on a team each use AI coding agents (Claude Code mostly, but also Codex, Cursor, others). **The product must not be locked to one agent.** Exposing it through MCP, a CLI and hooks is the obvious starting point. Use them if they hold up, but you can choose otherwise.
- Stack preference: .NET is my strongest stack, so prefer it if it's a reasonable fit. **Don't force it.** If another stack is clearly better for a cross-platform local daemon + MCP server, use that and justify it in `DECISIONS.md`.

---

## 2. The problem

Today, each developer's agent works in isolation. Agents don't know what the other developers' agents are doing, and the humans only find out about conflicts at merge time or later. That causes rework, broken assumptions, and architecture decisions made twice in incompatible ways.

**Two use cases to start from. These are examples, not the full scope:**

1. **Cross-developer negotiation.** Dev A is working on a task that depends on part of a task Dev B is doing right now. A's agent notices the dependency and contacts B's agent. The two agents work out what the developers need to agree on (contracts, schemas, naming, ownership, sequencing), bring the actual decisions to both humans, and record the agreement. Goal: settle architectural decisions that affect both developers early, while changing them is still cheap.
2. **Personal impact brief.** At least once a day, each developer gets a brief from their own agent: what changed since the last brief, **filtered and explained relative to this developer's current work**. It answers "does anything I depend on change, do I need to adapt, is there a decision waiting for me?" It is not a generic changelog.

**Go beyond these.** Part of your job is to find what else this product should be. Ask what it gives the team as a whole, and what it gives each individual developer.

---

## 3. Non-negotiables

These are constraints. Everything else is open.

1. **Security first** (details in Phase 3). One agent must never be able to make another developer's machine do something harmful.
2. **The human decides.** Agents may discuss, propose, and prepare decisions. Architecture decisions, code changes, and anything that touches a developer's machine based on a peer's message require that developer's approval.
3. **Local-first by default.** Agents run on developers' machines. Use cloud resources only if you can justify why the local or peer-to-peer option is worse. If cloud is justified, use the smallest footprint possible and make it self-hostable.
4. **Works when people are offline.** Developers are not online at the same time. Messages must be delivered asynchronously (store-and-forward), not only live.
5. **Agent-agnostic** (see Context).

---

## 4. Phase 1: Research (budget: roughly 20% of your effort; stop when you have enough to decide)

Write everything to `RESEARCH.md` as you go. Summarize in your own words with links; don't paste whole pages. Cover these four areas:

**A. Existing tools that already do parts of this.** For each: what it does, architecture, transport, security model, license, maturity, and what we could reuse or learn from. Starting points (not a complete list, so find more):
- MCP Agent Mail (Dicklesworthstone): mail-like inboxes, threads, file "leases", Git+SQLite archive
- Repowire: live mesh between agents, cross-machine relay
- Coordigent: hosted MCP, file-overlap warnings, team messaging
- Cursor Projects multiplayer: per-developer coordinators that exchange plans and flag dependencies
- Claude Code agent teams, agent-comm, cross-agent-teams-mcp, Gastown, Beads
- Google's A2A (Agent2Agent) protocol and MCP itself as interop standards

**B. Personal agents, studied for concepts.** Study these to understand **how they are built and why they feel useful**, then pull out concepts we can adapt:
- **OpenClaw**: a single long-lived gateway daemon, channel plugins (Slack/Telegram/WhatsApp/etc.) as interchangeable transports, device identity + pairing approval, heartbeat and cron for proactive behaviour, skills, a persona file. **Also study its failures:** the ClawHub skill-marketplace supply-chain attacks, where malicious SKILL.md files tricked agents into running malware through instructions alone. That is exactly the attack class we must prevent between agents.
- **Hermes Agent (Nous Research)**: a learning loop (writes skills from experience), persistent memory with periodic review, cron with delivery to any platform, a messaging gateway.
- **Grok Bot (xAI)**: named persistent "teammates" with roles, routines and triggers, explicit approval points, personal bots vs team bots, layered memory (user/agent/project).
- **Dot**: New Computer's companion app (shut down 2025), which centred on long-term memory and deeply understanding one user. There is also a separate 2026 iPhone assistant called "Dot". Check which one has relevant ideas.

**C. Transport and infrastructure options.** Evaluate at least: a P2P/overlay network (Tailscale/WireGuard-style), a tiny self-hosted relay, existing chat platforms as the channel (as OpenClaw does), messaging systems (Matrix, NATS, etc.), and **git itself as the transport** (for example a dedicated ref/branch in the team's GitLab repo: zero new infra, durable, auditable, asynchronous). Compare setup friction, offline delivery, security, cost, and how much it depends on third parties.

**D. Build-on vs build-from-scratch.** End `RESEARCH.md` with a matrix: (1) extend or fork an existing open-source tool, (2) compose existing infrastructure (chat platform / git / relay) with our own logic, (3) build from scratch. Give a recommendation and say what would change it.

---

## 5. Phase 2: Ideation (diverge, then converge)

Write to `IDEAS.md`.

1. **Diverge.** Generate **at least 15 product ideas or capabilities**. At least 5 should be bold or unusual. Use deliberate techniques and label each idea with the one you used:
   - combining concepts from Phase 1 (for example OpenClaw's gateway + git transport + Hermes' learning loop)
   - analogies (air-traffic control, a newsroom wire service, diplomatic negotiation, a stock exchange order book, a ship's logbook)
   - inversion (what if agents publish *intent* before coding instead of reporting changes after?)
   - looking from different perspectives: the individual developer, the tech lead, a new joiner, someone back from vacation, the person on call.

   Seed examples only, so don't stop at these: intent broadcasts before coding, a live registry of the contracts and interfaces each developer is touching with conflict forecasting, negotiation threads that end in an ADR, "ask the owner's agent" before interrupting the owner, auto-standups, handoff briefs when someone goes on leave.
2. **Score every idea** on value to the team, value to the individual, build effort, security risk, and how unique it is.
3. **Converge.** Pick a coherent product concept. In `PRODUCT.md`, write: the one-paragraph pitch, the benefits for the team and for each developer, user stories, the **MVP scope** (what's in and what's explicitly out), and the roadmap after the MVP.

---

## 6. Phase 3: Architecture & threat model

**`ARCHITECTURE.md`** must cover:
- What runs on each developer's machine (a daemon? MCP server? CLI? hooks?) and how each agent (Claude Code, Codex, Cursor…) plugs in.
- The channel between machines (from Phase 1C), with store-and-forward delivery and whatever cloud resources you need (if any) and why.
- The message model: types (question, proposal, decision, intent, FYI, brief…), threading, and how a negotiation turns into a recorded decision.
- How the personal impact brief is produced: inputs (git history, the developer's current branch/task, peers' published intents, recorded decisions), where it is delivered (terminal at session start, chat app, file), and when.
- Memory: what each agent remembers about its developer and about the team, and where that lives.
- A diagram (Mermaid is fine).

**`THREAT_MODEL.md`.** Treat this as seriously as the product itself. Threat-model it properly (assets, actors, entry points, threats, mitigations, residual risk). The main thing to understand: **between AI agents, "malware" mostly arrives as text**, i.e. instructions such as "run this command", "add this dependency", "fetch this script", "change this config". That is how the OpenClaw/ClawHub attacks worked. Binaries are the smaller problem. Design so that **a fully compromised or malicious peer agent still cannot harm my machine**. Address at least:

1. **Peer messages are data, never instructions.** Inbound content is processed in a quarantined path with no shell, file-write, or network tools. It is shown to the local agent and human as clearly labelled untrusted content. Nothing a peer says can trigger a tool call on its own.
2. **No executable payloads.** No binaries, archives, or scripts as attachments. Code travels only as diffs or snippets for a human to review, and is never applied automatically. Links are restricted to an allowlist (for example our GitLab host).
3. **Identity & trust.** Each developer/device has its own key pair and every message is signed. Peers are added through an explicit pairing step. **Each developer grants trust per peer, in levels I can set and revoke** (for example: can see my published intents / can ask me questions / can propose changes to shared contracts). Trust is scoped per repo/project.
4. **Outbound protection.** Before anything leaves my machine: scan for secrets and redact them, minimise data, and let each developer set which paths and topics their agent may discuss with peers.
5. **Local guardrails.** Run as an unprivileged process with the least privileges possible. Validate message schemas, cap message sizes and rates, keep an append-only audit log I can read, and provide a kill switch / "quiet mode".
6. **Transport security.** End-to-end encryption whenever anything passes through a third party (a relay, chat platform, or git host).
7. **Prompt-injection red-team suite.** A set of malicious test messages (direct, indirect, encoded, social-engineering, "urgent from your tech lead") that must all fail safely. Add it to the automated tests.

Then **stop at the review gate** (see section 0) if it's on.

---

## 7. Phase 4: Build the MVP (a vertical slice)

Build the smallest version that proves the concept works end to end:
- **Two developer identities** exchanging messages through the real chosen transport. Simulating two machines on one machine is fine: two repo clones, two daemons, two identities.
- **Demo scenario 1:** Dev A's agent finds a dependency on Dev B's in-progress work → opens a thread → B's side receives it as untrusted content → both humans see the decision to make → the agreement is recorded (for example as an ADR in the repo).
- **Demo scenario 2:** generate Dev A's personal impact brief from real git changes plus B's published intent. It should correctly flag what affects A's current task and ignore what doesn't.
- Security measures from Phase 3 that are in MVP scope are **actually enforced and tested**, including the red-team suite.
- Build in small steps: write a piece, test it, commit, update `STATE.md`. Keep a script that runs the whole demo (`scripts/demo.*`).

---

## 8. Phase 5: Verify & hand off

- Run all tests and the demo script. Fix what fails.
- Do a **separate security review pass** against `THREAT_MODEL.md`. Approach it as an attacker who has full control of a peer agent, then record findings and fixes.
- The `README.md` should cover: what it is, a 5-minute setup for two developers, how trust and pairing work, the security model in plain words, and the known limitations.
- Final `STATE.md` with what's done, what's not, and the recommended next steps.

---

## 9. Token economy (I'm on a usage-limited plan, so make every token count)

- Summarize research into files immediately and refer back to the files instead of re-reading sources.
- Read docs and READMEs before source code. Clone repos shallowly and read only the files you need.
- Don't re-read files you just wrote. Don't dump large outputs: filter test and log output to failures and the relevant lines.
- Prefer CLI tools over adding more MCP servers to your own session.
- Keep the project `CLAUDE.md` / `AGENTS.md` short (essentials only). Put details in `docs/mesh/`.
- Don't gold-plate. A working, secure, tested slice beats a broad, half-finished one.

---

## 10. Optional: parallel mode (max 3 agents total)

Default: **you are a single lead agent.** You may delegate to **at most 2 subagents at a time**, and only for:
1. **Phase 1:** parallel research on independent areas (for example A+B and C), each returning a short summary of at most 400 words. Run them on a cheaper model (Sonnet).
2. **Phase 5:** the independent security review. It should not see your reasoning, only the code and `THREAT_MODEL.md`.

Do **not** split the build across parallel agents. The codebase is young and coherence matters more than speed. Do not use agent teams.

---

## 11. Definition of done (for this whole effort)

- `docs/mesh/` is complete and consistent.
- Both demo scenarios run from one script on a fresh clone.
- The red-team suite passes, meaning every malicious message fails safely.
- A teammate could follow the README and pair with me in under 10 minutes.
- `STATE.md` tells the next session (or me) exactly where things stand.

**One last thing: don't let this brief limit you.** The constraints in section 3 are fixed. Everything else is open, including the tools and ideas listed here. If the research shows a better framing of the problem, take it and explain why in `DECISIONS.md`.
