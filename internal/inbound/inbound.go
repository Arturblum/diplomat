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
	Failed      = "failed" // valid, but it could not be stored: the cursor stays put and the next sync retries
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
//	deliver | quarantine → advance cursor → audit
//
// The cursor moves only once the message is on disk or was refused on purpose (D-026). Dying in
// between replays the envelope, and the replay is recognised by its id: delivery is at-least-once,
// storage is once.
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
	// The envelope is authentic and in order. From here on every path either settles it (the cursor
	// moves past it) or fails without moving the cursor, so that the next sync tries again.
	id := env.ID
	var counted []string // rate counters this envelope used; given back if it has to be retried
	fail := func(what string, err error) Outcome {
		for _, k := range counted {
			p.Repo.RateUndo(k)
		}
		p.Repo.Audit("store-failed", fmt.Sprintf("from=%s id=%.12s %s: %v (will retry)", env.From, id, what, err))
		return Outcome{Status: Failed, Reason: what + ": " + err.Error(), ID: id}
	}
	settle := func(o Outcome) Outcome {
		cursors[env.From] = cur
		if err := p.Repo.SaveCursors(cursors); err != nil {
			return fail("cannot save the read position", err)
		}
		return o
	}
	refuse := func(reason string) Outcome { return settle(p.drop(refDevice, reason)) }

	stored, err := p.Repo.HasMessage(id)
	if err != nil {
		return fail("cannot read stored messages", err)
	}
	if stored { // by a run that died before it could move the cursor
		return settle(Outcome{Status: Duplicate, ID: id})
	}

	mine := false
	for _, t := range env.To {
		if t == p.Dev.Card.DeviceID {
			mine = true
		}
	}
	if !mine {
		return settle(Outcome{Status: NotForMe, ID: id})
	}
	level := peer.Trust[p.RepoID]
	if level < message.TrustObserve {
		return refuse("peer is blocked in this repository")
	}
	set := p.Repo.Settings()
	counted = append(counted, "peer:"+env.From)
	if n := p.Repo.RateAdd("peer:"+env.From, p.now()); n > set.Share.MaxPerPeerDay {
		return refuse("per-peer rate cap exceeded")
	}

	pt, err := envelope.Open(env, p.Dev)
	if err != nil {
		return refuse(err.Error())
	}
	m, err := message.Parse(pt)
	if err != nil {
		return refuse(err.Error())
	}
	if m.From != env.From || m.Repo != env.Repo || !sameRecipients(m.To, env.To, env.From) {
		return refuse("inner message disagrees with its envelope")
	}
	warnings, err := message.Validate(m, message.Policy{URLHosts: set.Share.URLHosts})
	if err != nil {
		return refuse("invalid message: " + err.Error())
	}
	if (kind == envelope.KindPresence) != (m.Type == message.TypeBeacon) {
		return refuse("message type does not belong on this ref")
	}
	if min := message.TypeMinTrust[m.Type]; level < min {
		return refuse(fmt.Sprintf("trust %q is too low for a %s message", message.TrustName(level), m.Type))
	}
	if m.Type == message.TypeProposal {
		in := map[string]bool{}
		for _, d := range m.Proposal.Parties {
			in[d] = true
		}
		if !in[env.From] || !in[p.Dev.Card.DeviceID] {
			return refuse("proposal does not list both its sender and this device as parties")
		}
	}
	if m.Thread != "" {
		key := "thread:" + m.Thread + ":" + env.From
		counted = append(counted, key)
		if n := p.Repo.RateAdd(key, p.now()); n > set.Share.MaxPerThreadDay {
			return refuse("per-thread rate cap exceeded")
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
	if len(reasons) > 0 {
		err := p.Repo.AppendHeld(store.Held{ID: id, From: env.From, FromName: peer.Card.Name, TS: p.now().UTC().Format(time.RFC3339), Reasons: reasons, Msg: m})
		if err != nil {
			return fail("cannot store the held message", err)
		}
		o := settle(Outcome{Status: Quarantined, Reason: fmt.Sprint(reasons), ID: id, Msg: m})
		if o.Status == Quarantined {
			p.Repo.Audit("quarantine", fmt.Sprintf("from=%s type=%s id=%.12s reasons=%v", env.From, m.Type, id, reasons))
		}
		return o
	}
	if kind == envelope.KindPresence {
		err = p.Repo.SavePresence(store.PresenceRec{From: env.From, FromName: peer.Card.Name, TS: env.TS, Msg: m})
	} else {
		err = p.Repo.AppendInbox(store.Record{ID: id, From: env.From, FromName: peer.Card.Name, TS: env.TS, Seen: p.now().UTC().Format(time.RFC3339Nano), Trust: level, Warnings: warnings, Msg: m})
	}
	if err != nil {
		return fail("cannot store the message", err)
	}
	o := settle(Outcome{Status: Delivered, ID: id, Msg: m})
	if o.Status == Delivered {
		p.Repo.Audit("accept", fmt.Sprintf("from=%s type=%s id=%.12s", env.From, m.Type, id))
	}
	return o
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
