package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/store"
	"github.com/Arturblum/agent-diplomat/internal/threads"
)

func trustName(l int) string { return message.TrustName(l) }

// fenceBlock fences peer prose. The header names the sender by display name AND device id prefix,
// because display names are self-chosen and can mimic a teammate.
func fenceBlock(from, device string, trust int, body string) string {
	id := device
	if len(id) > 8 {
		id = id[:8]
	}
	return message.Fence(fmt.Sprintf("%s (device %s)", from, id), trustName(trust), body)
}

// RenderMessage renders one delivered message. Peer prose is fenced; structured fields are shown as fields.
func RenderMessage(r store.Record) string {
	m := r.Msg
	var b strings.Builder
	fmt.Fprintf(&b, "%s from %s [%.12s]", m.Type, r.FromName, r.ID)
	switch m.Type {
	case message.TypeIntent:
		fmt.Fprintf(&b, " with %d surface(s)", len(m.Intent.Surfaces))
	case message.TypeProposal:
		fmt.Fprintf(&b, " topic %s, %d options", m.Proposal.Topic, len(m.Proposal.Options))
	case message.TypePosition:
		fmt.Fprintf(&b, " option %s", m.Position.Option)
	case message.TypeAccord, message.TypeRatify, message.TypeReject:
		fmt.Fprintf(&b, " option %s (role %s)", m.Decision.Option, m.Role)
	}
	b.WriteString("\n")
	if len(r.Warnings) > 0 {
		fmt.Fprintf(&b, "  warnings: %s\n", strings.Join(r.Warnings, "; "))
	}
	var prose strings.Builder
	if m.Subject != "" {
		fmt.Fprintf(&prose, "subject: %s\n", m.Subject)
	}
	if m.Body != "" {
		fmt.Fprintf(&prose, "%s\n", m.Body)
	}
	if m.Intent != nil {
		fmt.Fprintf(&prose, "branch: %s\ntask: %s\nsummary: %s\n", m.Intent.Branch, m.Intent.Task, m.Intent.Summary)
	}
	for _, d := range m.Design {
		fmt.Fprintf(&prose, "design [%s] %s: %s (%s)\n", d.Topic, d.Status, d.Choice, d.Rationale)
	}
	if m.Proposal != nil {
		fmt.Fprintf(&prose, "question: %s\n", m.Proposal.Question)
		for _, o := range m.Proposal.Options {
			fmt.Fprintf(&prose, "option %s: %s: %s\n", o.ID, o.Label, o.Detail)
		}
	}
	if m.Position != nil {
		for _, a := range m.Position.Arguments {
			fmt.Fprintf(&prose, "argument (%s): %s refs=%v\n", a.Criterion, a.Claim, a.Refs)
		}
		for _, c := range m.Position.Concessions {
			fmt.Fprintf(&prose, "concession: %s\n", c)
		}
		for _, c := range m.Position.Asks {
			fmt.Fprintf(&prose, "ask: %s\n", c)
		}
	}
	for _, s := range m.Snippets {
		fmt.Fprintf(&prose, "snippet (%s, display-only):\n%s\n", s.Lang, s.Text)
	}
	if strings.TrimSpace(prose.String()) != "" {
		b.WriteString(fenceBlock(r.FromName, r.From, r.Trust, prose.String()) + "\n")
	}
	return b.String()
}

// RenderInbox lists delivered peer messages. Quarantined messages are NEVER included.
// The bool reports whether any peer content was rendered (so the caller can taint the session).
func (a *App) RenderInbox(limit int) (string, bool) {
	in, _ := a.Repo.Inbox()
	if limit > 0 && len(in) > limit {
		in = in[len(in)-limit:]
	}
	if len(in) == 0 {
		return "No messages.", false
	}
	var b strings.Builder
	b.WriteString(message.Preamble + "\n\n")
	for _, r := range in {
		b.WriteString(RenderMessage(r) + "\n")
	}
	return b.String(), true
}

// RenderThread shows a thread: states and fields first, peer prose fenced.
func (a *App) RenderThread(t *threads.Thread) (string, bool) {
	me := a.Dev.Card.DeviceID
	var b strings.Builder
	b.WriteString(message.Preamble + "\n\n")
	fmt.Fprintf(&b, "Thread %s\n  topic: %s\n  state: %s\n  parties: ", t.ID, t.Proposal.Topic, t.State)
	var ps []string
	for _, p := range t.Proposal.Parties {
		ps = append(ps, t.Name(p))
	}
	sort.Strings(ps)
	b.WriteString(strings.Join(ps, ", ") + "\n")
	if t.Option != "" {
		fmt.Fprintf(&b, "  agreed option: %s (terms hash %.16s)\n", t.Option, t.TermsHash)
	}
	if need, why := t.NeedsHuman(me); need {
		fmt.Fprintf(&b, "  NEEDS YOU: %s\n", why)
	}
	for _, e := range t.Entries {
		who := e.FromName
		if e.Mine {
			who = "you"
		}
		m := e.Msg
		fmt.Fprintf(&b, "\n[%s] %s %.12s\n", who, m.Type, e.ID)
		var prose strings.Builder
		switch m.Type {
		case message.TypeProposal:
			fmt.Fprintf(&prose, "question: %s\n", m.Proposal.Question)
			for _, o := range m.Proposal.Options {
				fmt.Fprintf(&prose, "option %s: %s: %s\n", o.ID, o.Label, o.Detail)
			}
		case message.TypePosition:
			fmt.Fprintf(&b, "  option %s, round %d\n", m.Position.Option, m.Position.Round)
			for _, a := range m.Position.Arguments {
				fmt.Fprintf(&prose, "argument (%s) refs=%v: %s\n", a.Criterion, a.Refs, a.Claim)
			}
			for _, c := range m.Position.Concessions {
				fmt.Fprintf(&prose, "concession: %s\n", c)
			}
			for _, c := range m.Position.Asks {
				fmt.Fprintf(&prose, "ask: %s\n", c)
			}
		case message.TypeAccord, message.TypeRatify, message.TypeReject:
			fmt.Fprintf(&b, "  option %s, role %s\n", m.Decision.Option, m.Role)
			if m.Decision.Note != "" {
				fmt.Fprintf(&prose, "note: %s\n", m.Decision.Note)
			}
		default:
			if m.Body != "" {
				fmt.Fprintf(&prose, "%s\n", m.Body)
			}
		}
		if strings.TrimSpace(prose.String()) != "" {
			if e.Mine {
				b.WriteString(indentText(prose.String()))
			} else {
				b.WriteString(fenceBlock(e.FromName, e.From, e.Trust, prose.String()) + "\n")
			}
		}
	}
	return b.String(), true
}

func indentText(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n") + "\n"
}
