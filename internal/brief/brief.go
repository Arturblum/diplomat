// Package brief renders the personal impact brief: what changed that matters to THIS developer's
// current work, what waits for their decision, and what their envoy did while they were away.
// Peer prose is always inside untrusted-content fences; everything else is generated from fields.
package brief

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/design"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/threads"
)

// Inputs is everything the brief is made of.
type Inputs struct {
	Me          string
	MyName      string
	Threads     map[string]*threads.Thread
	Conflicts   []design.Conflict
	Treaties    []string // ADR files that landed on the default branch since the last brief
	Quarantined int
	Since       string // RFC3339Nano of the previous brief ("" = first)
	Now         time.Time
	Peers       []string // names of peers whose beacons/intents were considered
}

// Brief is the structured result; Markdown renders it.
type Brief struct {
	NeedsYou    []string
	Interrupt   []string
	Brief       []string
	WhileAway   []string
	Unrecorded  []string // my own architecture-significant additions with no design item
	Treaties    []string
	Omitted     int
	Quarantined int
	Header      string
	HasContent  bool
}

func fenceTheirs(peer, device, trust string, it *message.DesignItem) string {
	if it == nil {
		return ""
	}
	if len(device) > 8 {
		device = device[:8]
	}
	return message.Fence(fmt.Sprintf("%s (device %s)", peer, device), trust, fmt.Sprintf("topic=%s status=%s choice: %s\nrationale: %s", it.Topic, it.Status, it.Choice, it.Rationale))
}

func describe(c design.Conflict) string {
	var b strings.Builder
	fmt.Fprintf(&b, "**%s** (%s): %s", c.Class, c.Level, c.Summary)
	if c.ADR != "" {
		fmt.Fprintf(&b, " [%s]", c.ADR)
	}
	if len(c.Uses) > 0 {
		var us []string
		for _, u := range c.Uses {
			us = append(us, fmt.Sprintf("`%s:%d`", u.File, u.Line))
		}
		fmt.Fprintf(&b, "\n  - you use it at %s", strings.Join(us, ", "))
	}
	if c.Mine != nil {
		fmt.Fprintf(&b, "\n  - your choice on `%s`: %q (%s)", c.Mine.Topic, c.Mine.Choice, c.Mine.Status)
	}
	if c.Theirs != nil {
		b.WriteString("\n" + indent(fenceTheirs(c.Peer, c.PeerDev, "observe", c.Theirs)))
	}
	if c.Class == design.ClassDesignVsDesign || c.Class == design.ClassDesignVsADR {
		if c.PeerDev != "" {
			fmt.Fprintf(&b, "\n  - next: tell your agent \"talk to %s's agent about %s\"", c.Peer, c.Topic)
		}
	}
	return b.String()
}

func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "    " + l
	}
	return strings.Join(lines, "\n")
}

// FromPeers reports whether the brief carries anything beyond my own work, i.e. whether showing it
// to an agent counts as surfacing peer content (and so taints the session).
func (br Brief) FromPeers() bool {
	return len(br.NeedsYou)+len(br.Interrupt)+len(br.Brief)+len(br.WhileAway)+len(br.Treaties)+br.Quarantined > 0
}

// Build assembles the structured brief.
func Build(in Inputs) Brief {
	br := Brief{Quarantined: in.Quarantined, Treaties: in.Treaties}
	for _, t := range threads.Sorted(in.Threads) {
		if need, why := t.NeedsHuman(in.Me); need {
			br.NeedsYou = append(br.NeedsYou, fmt.Sprintf("thread `%.12s` (%s): %s. Run `diplomat thread show %.12s`.", t.ID, t.Proposal.Topic, why, t.ID))
		}
		if line := whileAway(t, in); line != "" {
			br.WhileAway = append(br.WhileAway, line)
		}
	}
	for _, c := range in.Conflicts {
		switch {
		case c.Class == design.ClassUnrecorded:
			br.Unrecorded = append(br.Unrecorded, c.Summary)
		case c.Level == design.Interrupt:
			br.Interrupt = append(br.Interrupt, describe(c))
		case c.Level == design.Brief:
			br.Brief = append(br.Brief, describe(c))
		default:
			br.Omitted++
		}
	}
	br.HasContent = br.FromPeers() || len(br.Unrecorded) > 0
	return br
}

// whileAway summarises what the envoys did in a thread since the previous brief.
func whileAway(t *threads.Thread, in Inputs) string {
	var lines []string
	for _, e := range t.Entries {
		if in.Since != "" && !message.TSLess(in.Since, e.TS) {
			continue
		}
		who := "you (your envoy)"
		if !e.Mine {
			who = e.FromName
		}
		m := e.Msg
		switch m.Type {
		case message.TypePosition:
			var crit []string
			for _, a := range m.Position.Arguments {
				crit = append(crit, a.Criterion)
			}
			s := fmt.Sprintf("%s argued for `%s` citing [%s] (round %d)", who, m.Position.Option, strings.Join(crit, ", "), m.Position.Round)
			if len(m.Position.Concessions) > 0 {
				s += "; conceded"
			}
			lines = append(lines, s)
		case message.TypeAccord:
			lines = append(lines, fmt.Sprintf("%s initialed `%s`", who, m.Decision.Option))
		case message.TypeEscalate:
			lines = append(lines, fmt.Sprintf("%s escalated to a human", who))
		case message.TypeRatify:
			lines = append(lines, fmt.Sprintf("%s ratified `%s`", who, m.Decision.Option))
		case message.TypeProposal:
			lines = append(lines, fmt.Sprintf("%s opened the thread", who))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	out := fmt.Sprintf("thread `%.12s` on `%s`: state **%s**", t.ID, t.Proposal.Topic, t.State)
	for _, l := range lines {
		out += "\n  - " + l
	}
	return out
}

// Markdown renders the brief.
func Markdown(in Inputs, br Brief) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Diplomat brief for %s, %s\n\n", in.MyName, in.Now.Format("2006-01-02 15:04"))
	if !br.HasContent {
		b.WriteString("Nothing that affects your current work, and nothing waiting for you.")
		if br.Omitted > 0 {
			fmt.Fprintf(&b, " (%d internal-only overlaps omitted)", br.Omitted)
		}
		b.WriteString("\n")
		return b.String()
	}
	section := func(title string, items []string) {
		if len(items) == 0 {
			return
		}
		fmt.Fprintf(&b, "## %s (%d)\n\n", title, len(items))
		for _, it := range items {
			b.WriteString("- " + it + "\n")
		}
		b.WriteString("\n")
	}
	section("Needs you", br.NeedsYou)
	section("Conflicts to settle now", br.Interrupt)
	section("While you were away: what your envoy did", br.WhileAway)
	section("Affects your work (FYI)", br.Brief)
	section("Record or announce? (your own new decisions)", br.Unrecorded)
	section("New decisions on the default branch", br.Treaties)
	if br.Quarantined > 0 {
		fmt.Fprintf(&b, "## Held back\n\n%d peer message(s) were quarantined and are NOT shown to agents. Review with `diplomat quarantine`.\n\n", br.Quarantined)
	}
	if br.Omitted > 0 {
		fmt.Fprintf(&b, "_%d internal-only overlaps omitted._\n", br.Omitted)
	}
	return b.String()
}

// Summary is the short text the SessionStart hook injects: only things that need a decision.
func Summary(br Brief) string {
	var parts []string
	if n := len(br.NeedsYou); n > 0 {
		parts = append(parts, fmt.Sprintf("%d thread(s) need your decision", n))
	}
	if n := len(br.Interrupt); n > 0 {
		parts = append(parts, fmt.Sprintf("%d conflict(s) to settle", n))
	}
	if n := len(br.WhileAway); n > 0 {
		parts = append(parts, fmt.Sprintf("%d negotiation(s) progressed while you were away", n))
	}
	if n := len(br.Brief); n > 0 {
		parts = append(parts, fmt.Sprintf("%d change(s) that touch your work", n))
	}
	if n := len(br.Unrecorded); n > 0 {
		parts = append(parts, fmt.Sprintf("%d design decision(s) to record or announce", n))
	}
	sort.Strings(parts)
	return strings.Join(parts, "; ")
}
