# Decisions (ADR-style, newest last)

Format: **Context · Options · Decision · Why**. Keep each entry short.

## D-001 Product name: "Diplomat"
- **Context:** Brief uses the working name "Agent Mesh"; the repo is `agent-diplomat`.
- **Options:** Agent Mesh; Diplomat; Embassy; Courier.
- **Decision:** **Diplomat** (CLI `diplomat`). Light metaphor where it helps: the encrypted git transport is the *pouch*; pairing is *accreditation*; a recorded agreement is a *treaty* (an ADR). User-facing commands stay plain English.
- **Why:** Matches the repo; diplomacy is the right analogy — agents represent their principals, negotiate, but cannot sign for them. Folder stays `docs/mesh/` as the brief requires.

## D-002 Work on branch `mesh/mvp`, commit at milestones, don't push (*superseded by D-028*)
- **Context:** Brief asks for milestone commits; repo is fresh on `main`.
- **Decision:** All work on `mesh/mvp`; no pushes (pushing is outside-repo and the user didn't ask).
- **Why:** Keeps `main` clean until the human reviews; nothing irreversible.

## D-003 Stack: .NET 10, single binary (*superseded by D-011*)
- **Context:** Needs to be a cross-platform CLI + MCP stdio server + hook handler. The owner's strongest stack is .NET.
- **Options:** .NET 10; Go (static binary, good crypto); TypeScript/Node (reference MCP SDK, `npx` distribution).
- **Decision:** .NET 10 + official `ModelContextProtocol` SDK (2.4.0) + `NSec.Cryptography` (libsodium) for Ed25519/X25519/XChaCha20-Poly1305. Ship as a `dotnet tool` now; self-contained single-file per OS later.
- **Why:** Verified on this machine: the packages restore and the crypto round-trips. .NET has a first-party MCP SDK and runs well on macOS/Windows/Linux. Go would win only on binary size, which doesn't matter here.

## D-004 Transport: git "pouch" refs in the team repo
- **Context:** Must be async store-and-forward, local-first, minimal new infra, on GitLab.
- **Options:** P2P overlay; self-hosted relay; chat platforms; Matrix/NATS; git refs (RESEARCH §C).
- **Decision:** One single-writer append-only ref per device, `refs/diplomat/pouch/<deviceId>`, with signed + E2E-encrypted envelopes. Fallback namespace `diplomat/pouch/*` branches with `-o ci.skip` if GitLab rejects custom refs. The transport stays behind an interface so a relay can be added later.
- **Why:** Zero new infra and zero cost, offline by nature, reuses GitLab membership as access control, auditable. Single-writer refs remove push contention. The host is treated as untrusted, so the security model doesn't depend on GitLab.
- **Would change if:** custom refs and branch pouches are both unacceptable, or real-time negotiation becomes a must (→ relay).

## D-005 No daemon in the MVP
- **Context:** The brief suggests a daemon; OpenClaw/Hermes use gateways.
- **Decision:** Diplomat is daemonless. It syncs on session start, on MCP calls (throttled) and on `diplomat sync`. Scheduled sync and briefs come later via the OS scheduler, not a resident process.
- **Why:** No listening socket and no long-lived process means a much smaller attack surface and nothing to keep running on Windows/macOS/Linux. Git is already the store-and-forward, so a daemon would add nothing for async delivery.

## D-006 Crypto: encrypt-then-sign envelopes, age-style multi-recipient wrapping (*superseded by D-012*)
- **Decision:** Content key → XChaCha20-Poly1305 (AAD = canonical header). Per recipient: X25519(ephemeral, recipient) → HKDF-SHA256 → wrap. Ed25519 signature by the sender over header + ciphertext. Per-sender `seq` + `prev` hash chain.
- **Why:** age and sealed boxes alone don't authenticate the sender (RESEARCH §C); git commit signatures don't stop ref rewrites. A message-level signature makes the carrier irrelevant to integrity.

## D-007 Deterministic core; no LLM inside Diplomat
- **Decision:** The inbound pipeline, collision forecast and brief are deterministic code. Natural-language polish is left to the developer's own agent, which receives fenced data.
- **Why:** An LLM in the inbound path is itself an injection target and makes tests flaky. Deterministic relevance is testable ("flags what affects A, ignores the rest"). A tool-less "quarantined LLM" summariser can come later if needed.

## D-008 Human-only verbs are CLI-only
- **Decision:** `pair`, `trust`, `ratify`, `reject`, `policy`, `quiet off` exist only in the CLI (ratify/reject need an interactive TTY confirmation). They are absent from MCP, and the PreToolUse hook denies agents from invoking them.
- **Why:** Non-negotiable #2. The agent can prepare a decision but can't sign it. The residual risk (a determined local agent with a shell) is documented in THREAT_MODEL §6.

## D-009 Reframing: intent-first, not change-reporting
- **Context:** The brief starts from "agents discover dependencies and negotiate" plus a daily changelog-style brief.
- **Decision:** Make the **intent** (published before coding) the core primitive. Forecasts, negotiation triggers and the brief are all computed from intents + working sets + treaties.
- **Why:** Conflicts are cheapest to settle *before* code exists (IDEAS #1/#2/#19). One small data model (intent, thread, treaty) serves every use case and the roadmap ideas.

## D-010 Local store: JSON/JSONL files, not SQLite (MVP)
- **Decision:** `~/.diplomat` uses JSON files and append-only JSONL (inbox, threads, audit).
- **Why:** Volumes are tiny (dozens of messages/day). Files are human-auditable, there is no native dependency, and it is trivially cross-platform. Revisit if search or volume demands it.

## D-011 Stack: Go, single static binary (supersedes D-003)
- **Context:** The owner asked whether a better-suited stack exists (2026-11-25) and chose to switch.
- **Options:** Go; .NET 10 + Native AOT; Rust; TypeScript.
- **Decision:** Go (built with 1.27; minimum lowered to 1.26 on 2026-12-31, the oldest release Go still supports and the lowest the dependencies allow), using `filippo.io/age` v1.3.2, `crypto/ed25519`, the official `github.com/modelcontextprotocol/go-sdk` v1.8.0, and `git` via `os/exec` with fixed argument arrays.
- **Why:** One static binary cross-compiled from one machine to macOS/Windows/Linux with no runtime. Fastest process startup, which matters because hooks run on every agent tool call (measured: Go ~80 ms vs .NET JIT ~166 ms per invocation on this Intel Mac). age gives an audited encryption format instead of our own composition. The closest tools in this space are Go (Repowire, Beads, Gas Town, git-bug). Cost: the owner's strongest stack is .NET, so code must stay simple and well commented.

## D-012 Crypto: age for encryption + Ed25519 envelope signature (supersedes D-006)
- **Decision:** The inner message is encrypted with age to all recipients' X25519 keys. An Ed25519 signature covers the canonical header plus the age ciphertext. The inner message repeats `from`/`repo`/`to` (anti-forwarding). Per-sender `seq` + `prev` chain.
- **Why:** Audited, well-specified encryption; only the signature layer is ours, and it is a single standard primitive.

## D-013 "Shared surfaces" instead of "contracts"
- **Context:** The owner pointed out that collisions aren't only about code contracts.
- **Decision:** Generalise to typed surfaces: file, symbol, route, schema, config, dependency, infra, api-spec (detected), plus event, behavior, convention (declared). Collision levels: overlap / depends / adjacent. See ARCHITECTURE §6.
- **Why:** Real conflicts happen in migrations, config keys, package bumps and CI just as often as in interfaces. One model covers them all, with detectors that are cheap and deterministic.

## D-014 Working-set beacon for live awareness without a ticket
- **Context:** The owner asked how peers can know what a developer is doing when nobody declared an intent.
- **Options:** (a) rely on declared intents; (b) a resident daemon with a file watcher streaming changes; (c) a debounced, hook-triggered beacon on a replaceable presence ref.
- **Decision:** (c). An automatic, identifiers-only beacon published to `refs/diplomat/presence/<device>`, triggered by agent PostToolUse hooks and git post-commit/checkout/merge hooks. Peers pick it up through throttled background fetches; a PreToolUse warning fires before editing a colliding file. `diplomat watch` (b) is opt-in on the roadmap.
- **Why:** Keeps the daemonless, no-listening-socket design (D-005) while giving minute-level awareness. A replaceable ref avoids history growth. The privacy controls (show/pause/policy/private branches) keep the developer in charge of what is shared.

## D-015 This repository's own secret guard
- **Context:** This repo may become public; the owner requires that no secret can ever reach the remote.
- **Decision:** Fail-closed `pre-commit` + `pre-push` hooks (gitleaks 8.30.1 with default rules + custom rules, forbidden secret file names, no inline suppressions or ignore files), activated by `scripts/setup-dev.sh|.ps1`. A Claude Code `PreToolUse` guard denies hook bypasses (skip-verify flags, hooks-path changes) and asks before agents edit guard files. A CI full-history scan is the last net. `AGENTS.md` states the rules for every agent.
- **Why:** Defence in depth. Hooks prevent; the agent guard stops the most likely bypass (an agent "fixing" a blocked commit); CI detects clones where hooks were never activated. Tests build fake secrets at runtime so no allowlist hole is needed.
- **Side effect:** the agent guard also refuses *any* shell command whose text mentions those bypass flags, even in docs or grep, so agents edit such text with file-edit tools instead.
- **Limit:** git can't force hooks on a fresh clone, and a human can always bypass locally. Recommended: enable GitHub push protection on the remote as a server-side block.

## D-016 Conflicts are ranked by meaning, not by file overlap
- **Context:** The owner: "changing the same file doesn't mean a conflict; design choices (ADRs) matter more than code."
- **Options:** (a) report any surface overlap; (b) an LLM inside Diplomat judges every change; (c) deterministic significance + design-level objects, with judgment left to each developer's own agent.
- **Decision:** (c). Every surface change is classified `breaking`/`additive`/`internal`, and internal-only changes are suppressed. Conflict classes are ranked: design-vs-design, design-vs-ADR, breaking dependency (interrupt), then drift candidates, additive/overlap (brief), then internal (suppressed). Diplomat emits candidates with evidence; the local agent decides what is real. See ARCHITECTURE §7.
- **Why:** It cuts noise without putting an LLM into the untrusted inbound path (D-007), and stays testable: the demo must show an internal-only change being ignored.

## D-017 Design decisions are first-class: design items + ADR index
- **Decision:** Each developer's agent records **design items** about its own developer's work (`topic` from a team taxonomy, `choice`, `governs`, relation to ADRs). They are shared after the developer confirms. ADRs/treaties in `docs/decisions/` carry front matter (`topics`, `governs`, `supersedes`), indexed from `origin/<default>` only. Ratified treaties are written with that front matter, so agreements govern future detection. The agent prompts for unrecorded architecture-significant decisions.
- **Why:** The expensive conflicts are conceptual (two approaches, or silently contradicting an ADR), and they show up in no diff. The developer's own agent is the only party that understands the intent behind its developer's code, and it writes items about *its own* work, so no peer content is involved on the writing side.
- **Trade-off:** It relies on agents and developers recording items; the "unrecorded decision" prompt and drift candidates are the safety net.

## D-018 Envoys negotiate autonomously; agents initial, humans ratify
- **Context:** The owner: agents should discuss and converge even while their developers are away; each defends its own task but agrees according to the client's spec and requirements; the developer is updated later and can send their agent back.
- **Options:** (a) negotiation only during the developer's live session; (b) the developer's main coding agent handles inbound negotiation inline; (c) a separate sandboxed **envoy** run (headless agent CLI, Diplomat envoy tools only) triggered by hooks and an opt-in OS scheduler.
- **Decision:** (c). Envoys may discuss, concede and **initial** within a human-set **mandate**. Only humans **ratify** (D-008). Initialed accords are non-binding and never change code. Thread states `open → discussing → initialed → ratified` (+ escalated/reopened/rejected). A shared fixed charter ranks arguments: client spec > ADRs > conventions > cost of change > sequencing. Default mandate: `autonomy: initial`; `security/*`, `auth/*` and `persistence/*` always escalate; `max_rounds: 6`.
- **Why:** (a) leaves conflicts waiting for the slowest calendar. (b) puts a whole hostile conversation into an agent with a shell. (c) is the brief's "quarantined path with no shell, file-write or network tools", and still daemonless (D-005). The initial/ratify split keeps non-negotiable #2 while the agents do the talking.
- **Testing:** the demo and the red-team suite use a deterministic scripted envoy (no LLM cost, reproducible). A live Claude envoy run is optional. Adapter verified: Claude Code (`-p`, `--tools`, `--strict-mcp-config`, `--allowedTools`, `--max-budget-usd`). Codex is not yet verified, so its adapter refuses to run until it is.

## D-019 The envoy model has no tools; it returns a JSON action (refines D-018)
- **Context:** D-018 proposed an envoy MCP profile (`position_post`, `accord_initial`, `escalate`).
- **Decision:** The Claude brain runs headless with `--tools ""`, `--strict-mcp-config`, `--disable-slash-commands`, `--no-session-persistence` and a JSON schema, in an empty temp directory, and returns one action object. `ParseAction` rejects unknown kinds and unknown fields. The engine applies the action through the mandate gate, verifies cited ADR ids and spec paths, and sends via the normal outbound pipeline. A unit test pins the isolation flags.
- **Why:** If the model has no tools, even a fully steered model can only produce text that Diplomat parses; there is no tool surface to review. The gate lives in Go, not in a prompt.
- **Verification:** a live run of the Claude brain passed once (`DIPLOMAT_LIVE=1`, see STATE). Since D-025 the adapter checks `claude --help` for every flag it passes before each run and refuses to run otherwise.

## D-020 Threads are ordered by local receive time
- **Decision:** Inbox records store `Seen` (our clock) and threads sort by it; peer timestamps are informational only.
- **Why:** Accords are invalidated by later positions, so ordering matters for correctness; a peer's clock must not be able to reorder a thread. Own messages use our own clock too, so one machine's ordering is consistent.

## D-021 Fingerprints are 80-bit hex groups
- **Decision:** `XXXX-XXXX-XXXX-XXXX-XXXX` from SHA-256 of both public keys. The brief's word-list idea was dropped (no list to maintain).
- **Why:** 80 bits is far beyond what an interactive impersonation attempt can brute-force while two humans compare it aloud.

## D-022 Beacon and design items: agent-recorded items stay private until confirmed
- **Decision:** `design_record` over MCP stores an item as unconfirmed; only the human CLI (`design record`/`design confirm`) makes it shareable, and an agent edit of a confirmed item un-confirms it. Items with status `exploring` are never shared unless the policy says so.
- **Why:** The agent summarises its developer's thinking; the developer must approve what leaves the machine.

## D-023 Security review outcome: fixes and what stays a residual risk
- **Decision:** All 11 review findings were fixed except one accepted denial-of-service item (`SECURITY_REVIEW.md`). Notable design changes: unattended ratify exists only in `-tags demo` builds; the envoy may only initial a topic it has local evidence for (a peer-chosen topic label proves nothing); redaction runs after sanitising; proposals must list both sender and receiver as distinct device ids; fences name the sender by display name plus device id prefix, and duplicate display names are refused at pairing; agents cannot run `design record` or `quarantine`.
- **Why:** These closed the paths where peer-controlled text or labels could influence what an agent sees or what an envoy may settle, and removed a production backdoor.
- **Still true:** hooks are friction, not a sandbox (see THREAT_MODEL §6).

## D-024 GitLab custom refs verified on gitlab.com (updates D-004)
- **Evidence (2026-11-25):** on a private throwaway gitlab.com project (deleted afterwards), `diplomat doctor` pushed and deleted `refs/diplomat/doctor/*`; two identities paired and exchanged a presence beacon (force-updated ref) and an intent via `refs/diplomat/pouch/*` and `refs/diplomat/presence/*`; Dana received both, fenced; the fallback prefix `refs/heads/diplomat` also passed `doctor`. The refs did not appear as branches.
- **Decision:** keep `refs/diplomat/*` as the default. The branch-namespace fallback stays as the documented escape hatch.
- **Still unverified:** self-managed GitLab, push rules (signed commits, author email, secret detection), protected refs.

## D-025 Code review fixes (standards and spec)
- **Context:** a two-axis review of `mesh/mvp` against `main` (repo standards, and the brief plus design docs).
- **Decision:**
  - Timestamps are compared as times (`message.TSLess`), never as strings: RFC3339Nano drops trailing zeros, so string order could put an accord before the concession it follows and lose the initial.
  - The CLI parses flags strictly (`cmd/diplomat/flags.go`): unknown flags, missing values and stray arguments are errors, so `ratify T --optoin b` can't fall back to the default option.
  - The PreToolUse guard is one function (`app.GuardPreToolUse`), also used outside a Diplomat repo, so NotebookEdit is denied the same everywhere.
  - The Claude adapter is verified before each run (THREAT_MODEL §6.8).
  - Built what the spec asked for and the code lacked: the `thread_reply` MCP tool and `diplomat thread reply`, `trust --all`, intent expiry, breaking drift that interrupts, `state: merged` beacons, and the unrecorded-decision prompt. Deviations are listed in ARCHITECTURE §14.
  - Mandate budget: `maxUsdPerRun` was really a per-call cap and is now `maxUsdPerCall`. A stored mandate with the old key falls back to the default of $0.50. All budget fields can be set from the CLI.
- **Why:** these were correctness bugs or claims in the docs that the code did not meet.

## D-026 Store first, then move the read position
- **Context:** A second review (2026-12-31) found that the inbound pipeline saved a sender's cursor *before* storing the message, and ignored storage errors. A crash or a full disk in between lost the message for good, while the audit log and the sync summary said "accepted".
- **Options:** (a) only swap the two writes; (b) store → recognise replays by envelope id → move the cursor; (c) replace the JSONL files with SQLite transactions.
- **Decision:** (b). A message that cannot be stored is reported as `failed`, the cursor stays, the rest of that sender's chain waits, and the next sync tries again. A message refused on purpose still moves the cursor, so one bad message cannot block its sender. Inbox and quarantine writes are flushed to disk. A half-written last line is closed off before the next record. A retry gives back the rate counters it used.
- **Why:** (a) alone would duplicate messages after a crash, glue a retry onto a half-written line, and let retries exhaust the sender's daily cap: each one loses or repeats a message again. (c) solves it too, but D-010's reasons for plain files still hold at this volume.
- **Cost:** each new envelope scans the stored messages for its id. Fine for dozens of messages a day; revisit together with D-010.
- **Still open:** the sending side has a narrower version of this (`outbound.Send` commits to git before it saves its own chain state). Dying exactly there makes the next message reuse a sequence number.

## D-027 Only confirmed design items reach the envoy
- **Context:** The same review found that the envoy was given *all* of the developer's design items, including unconfirmed ones written by an agent. Such a note counted as the "local evidence" of D-023, so an agent could record a note and an envoy could then initial an accord on that topic. A test reproduced it.
- **Decision:** The envoy gets the same items a peer may see: confirmed, and not `exploring` unless the share policy allows it. Without one (or an accepted ADR), it escalates.
- **Why:** D-022 says an agent's note is not the developer's word until confirmed. Arguing it to a peer also shares it. The local forecast still uses unconfirmed items, because it never leaves the machine.

## D-028 Small PRs into `main`, squash-merged (supersedes D-002)
- **Context:** The MVP is finished, and `mesh/mvp` was moved to `main` with all its commits, so the build order stays visible. The GitHub repository was renamed from `agent-diplomat` to `diplomat`.
- **Decision:** Each change gets a short-lived branch and a PR into `main`. GitHub allows only squash merges and deletes the branch afterwards. The tag `mvp-history` marks the MVP with its original commits.
- **Why:** For small changes, one commit per PR is easier to read and revert than the steps in between.
- **Not changed:** the Go module path is still `github.com/Arturblum/agent-diplomat`. GitHub redirects it; renaming it touches every import, so it is a change of its own. Don't create a new repository under the old name: that breaks the redirect.
