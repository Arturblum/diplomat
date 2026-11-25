// Package inbound is the quarantined path every peer envelope goes through (ARCHITECTURE §10).
//
// It is PURE DATA PROCESSING by construction: it must never spawn processes, open network
// connections, or write anywhere except the local store. A test (TestPipelineIsPure) fails the
// build if this package imports os/exec, net or net/http.
package inbound

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/envelope"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/store"
)

// Statuses of an Outcome.
const (
	Delivered   = "delivered"
	Quarantined = "quarantined"
	Dropped     = "dropped"
	Duplicate   = "duplicate"
	NotForMe    = "notforme"
)

// Outcome describes what happened to one envelope.
type Outcome struct {
	Status string
	Reason string
	ID     string
	Msg    *message.Message
}

// Pipeline processes inbound envelopes for one device and repository.
type Pipeline struct {
	Dev    *identity.Device
	Home   *store.Home
	Repo   *store.Repo
	RepoID string
	Now    func() time.Time
}

func (p *Pipeline) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Pipeline) drop(from, reason string) Outcome {
	// A hostile peer must not be able to grow the audit log without bound: after a daily cap per
	// sender, drops are counted but written once as "suppressed".
	switch n := p.Repo.RateAdd("auditdrop:"+from, p.now()); {
	case n <= 100:
		p.Repo.Audit("drop", fmt.Sprintf("from=%s reason=%s", from, reason))
	case n == 101:
		p.Repo.Audit("drop", fmt.Sprintf("from=%s further drops from this sender are not logged individually today", from))
	}
	return Outcome{Status: Dropped, Reason: reason}
}

// Process runs one envelope through every check. refDevice is the device that owns the ref it was
// read from; kind is the ref kind it was found under (log or presence).
//
//	size cap → strict header → ref owner == sender → known & paired sender → signature →
//	seq/prev chain → addressed to me → trust ≥ observe → rate cap → decrypt → strict inner schema →
//	inner/outer agree → sanitise + grammars → trust gate by type → injection heuristics →
//	deliver | quarantine → audit
func (p *Pipeline) Process(refDevice, kind string, raw []byte) Outcome {
	env, err := envelope.Decode(raw)
	if err != nil {
		return p.drop(refDevice, "malformed envelope: "+err.Error())
	}
	if env.From != refDevice {
		return p.drop(refDevice, "sender does not own this ref")
	}
	if env.Kind != kind {
		return p.drop(refDevice, "envelope kind does not match its ref")
	}
	if env.Repo != p.RepoID {
		return p.drop(refDevice, "envelope is for a different repository")
	}
	peer, ok := p.Home.Peer(env.From)
	if !ok {
		return p.drop(refDevice, "sender is not paired")
	}
	if err := envelope.VerifySignature(env, peer.Card.SignKey()); err != nil {
		return p.drop(refDevice, err.Error())
	}

	// Chain: tampering, reordering, replay and rollback are detected here.
	cursors := p.Repo.Cursors()
	cur := cursors[env.From]
	if kind == envelope.KindLog {
		switch {
		case env.Seq <= cur.Seq:
			return Outcome{Status: Duplicate, ID: env.ID}
		case env.Seq != cur.Seq+1:
			return p.drop(refDevice, fmt.Sprintf("sequence gap (have %d, got %d)", cur.Seq, env.Seq))
		case env.Prev != cur.LastID:
			return p.drop(refDevice, "chain mismatch: history was rewritten")
		}
		cur.Seq, cur.LastID = env.Seq, env.ID
	} else {
		switch {
		case env.Seq == cur.PresenceSeq:
			return Outcome{Status: Duplicate, ID: env.ID}
		case env.Seq < cur.PresenceSeq:
			return p.drop(refDevice, "presence rollback")
		}
		cur.PresenceSeq = env.Seq
	}
	// The envelope is authentic and in order, so the cursor advances even if a later check drops it.
	cursors[env.From] = cur
	_ = p.Repo.SaveCursors(cursors)

	mine := false
	for _, t := range env.To {
		if t == p.Dev.Card.DeviceID {
			mine = true
		}
	}
	if !mine {
		return Outcome{Status: NotForMe, ID: env.ID}
	}
	level := peer.Trust[p.RepoID]
	if level < message.TrustObserve {
		return p.drop(refDevice, "peer is blocked in this repository")
	}
	set := p.Repo.Settings()
	if n := p.Repo.RateAdd("peer:"+env.From, p.now()); n > set.Share.MaxPerPeerDay {
		return p.drop(refDevice, "per-peer rate cap exceeded")
	}

	pt, err := envelope.Open(env, p.Dev)
	if err != nil {
		return p.drop(refDevice, err.Error())
	}
	m, err := message.Parse(pt)
	if err != nil {
		return p.drop(refDevice, err.Error())
	}
	if m.From != env.From || m.Repo != env.Repo || !sameRecipients(m.To, env.To, env.From) {
		return p.drop(refDevice, "inner message disagrees with its envelope")
	}
	warnings, err := message.Validate(m, message.Policy{URLHosts: set.Share.URLHosts})
	if err != nil {
		return p.drop(refDevice, "invalid message: "+err.Error())
	}
	if (kind == envelope.KindPresence) != (m.Type == message.TypeBeacon) {
		return p.drop(refDevice, "message type does not belong on this ref")
	}
	if min := message.TypeMinTrust[m.Type]; level < min {
		return p.drop(refDevice, fmt.Sprintf("trust %q is too low for a %s message", message.TrustName(level), m.Type))
	}
	if m.Type == message.TypeProposal {
		in := map[string]bool{}
		for _, d := range m.Proposal.Parties {
			in[d] = true
		}
		if !in[env.From] || !in[p.Dev.Card.DeviceID] {
			return p.drop(refDevice, "proposal does not list both its sender and this device as parties")
		}
	}
	if m.Thread != "" {
		if n := p.Repo.RateAdd("thread:"+m.Thread+":"+env.From, p.now()); n > set.Share.MaxPerThreadDay {
			return p.drop(refDevice, "per-thread rate cap exceeded")
		}
	}

	// Secondary defence: anything odd is held back from agents and shown only to the human.
	reasons := message.Suspicious(m)
	for _, w := range warnings {
		if strings.Contains(w, "invisible") {
			reasons = append(reasons, "hidden characters")
		}
	}
	reasons = uniq(reasons)
	id := env.ID
	if len(reasons) > 0 {
		_ = p.Repo.AppendHeld(store.Held{ID: id, From: env.From, FromName: peer.Card.Name, TS: p.now().UTC().Format(time.RFC3339), Reasons: reasons, Msg: m})
		p.Repo.Audit("quarantine", fmt.Sprintf("from=%s type=%s id=%.12s reasons=%v", env.From, m.Type, id, reasons))
		return Outcome{Status: Quarantined, Reason: fmt.Sprint(reasons), ID: id, Msg: m}
	}
	if kind == envelope.KindPresence {
		_ = p.Repo.SavePresence(store.PresenceRec{From: env.From, FromName: peer.Card.Name, TS: env.TS, Msg: m})
	} else {
		_ = p.Repo.AppendInbox(store.Record{ID: id, From: env.From, FromName: peer.Card.Name, TS: env.TS, Seen: p.now().UTC().Format(time.RFC3339Nano), Trust: level, Warnings: warnings, Msg: m})
	}
	p.Repo.Audit("accept", fmt.Sprintf("from=%s type=%s id=%.12s", env.From, m.Type, id))
	return Outcome{Status: Delivered, ID: id, Msg: m}
}

func sameRecipients(inner, outer []string, from string) bool {
	set := map[string]bool{from: true}
	for _, t := range inner {
		set[t] = true
	}
	oset := map[string]bool{}
	for _, t := range outer {
		oset[t] = true
	}
	if len(set) != len(oset) {
		return false
	}
	for k := range set {
		if !oset[k] {
			return false
		}
	}
	return true
}

func uniq(in []string) []string {
	m := map[string]bool{}
	var out []string
	for _, s := range in {
		if !m[s] {
			m[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
