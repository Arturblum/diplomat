// Package threads derives negotiation thread state from the messages both sides have seen.
//
// Lifecycle (ARCHITECTURE §8.4): open → discussing → initialed (every party's envoy signed the
// same accord text) → ratified (every party's HUMAN signed it). Side exits: escalated, rejected,
// withdrawn; "reopen" sends it back to discussing. Only a human ratification is binding.
package threads

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/store"
)

// States.
const (
	Open      = "open"
	Discuss   = "discussing"
	Initialed = "initialed"
	Ratified  = "ratified"
	Escalated = "escalated"
	Rejected  = "rejected"
	Withdrawn = "withdrawn"
)

// Entry is one message in a thread, from either side.
type Entry struct {
	ID       string
	From     string
	FromName string
	TS       string
	Mine     bool
	Trust    int
	Msg      *message.Message
}

// Thread is the derived view of one negotiation.
type Thread struct {
	ID        string
	Opener    string
	Proposal  *message.Proposal
	Entries   []Entry
	State     string
	Option    string // the option the accords/ratifications are about, when initialed or ratified
	TermsHash string
	Accords   map[string]string // party -> option accorded (valid only)
	Ratified  map[string]string // party -> option ratified by the human (valid only)
	Escalated map[string]string // party -> reason
	Rejected  map[string]bool
	Names     map[string]string
}

// Terms is the canonical text both envoys initial and both humans ratify. Its hash pins the accord:
// a change to the question, the option or the parties changes the hash and invalidates every signature.
func Terms(threadID string, p *message.Proposal, option string) string {
	var label, detail string
	for _, o := range p.Options {
		if o.ID == option {
			label, detail = o.Label, o.Detail
		}
	}
	parties := append([]string{}, p.Parties...)
	sort.Strings(parties)
	return fmt.Sprintf("diplomat-terms-v1\nthread:%s\nquestion:%s\noption:%s\nlabel:%s\ndetail:%s\nparties:%s", threadID, p.Question, option, label, detail, strings.Join(parties, ","))
}

// TermsHash is the hex SHA-256 of Terms.
func TermsHash(threadID string, p *message.Proposal, option string) string {
	h := sha256.Sum256([]byte(Terms(threadID, p, option)))
	return hex.EncodeToString(h[:])
}

// HasOption reports whether o is one of the proposal's options.
func (t *Thread) HasOption(o string) bool {
	for _, x := range t.Proposal.Options {
		if x.ID == o {
			return true
		}
	}
	return false
}

func (t *Thread) isParty(d string) bool {
	for _, p := range t.Proposal.Parties {
		if p == d {
			return true
		}
	}
	return false
}

// Build derives every thread I know about. me is my device id; names maps device id -> display name.
func Build(me string, inbox []store.Record, sent []store.Sent, names map[string]string) map[string]*Thread {
	var all []Entry
	for _, r := range inbox {
		ts := r.Seen
		if ts == "" {
			ts = r.TS
		}
		all = append(all, Entry{ID: r.ID, From: r.From, FromName: r.FromName, TS: ts, Trust: r.Trust, Msg: r.Msg})
	}
	for _, s := range sent {
		all = append(all, Entry{ID: s.ID, From: me, FromName: names[me], TS: s.TS, Mine: true, Msg: s.Msg})
	}
	sort.SliceStable(all, func(i, j int) bool { return message.TSLess(all[i].TS, all[j].TS) })

	out := map[string]*Thread{}
	for _, e := range all { // proposals open threads
		if e.Msg.Type == message.TypeProposal && e.Msg.Proposal != nil && partyOf(e.Msg.Proposal, me) && partyOf(e.Msg.Proposal, e.From) {
			out[e.ID] = &Thread{ID: e.ID, Opener: e.From, Proposal: e.Msg.Proposal, Entries: []Entry{e}, State: Open, Names: names,
				Accords: map[string]string{}, Ratified: map[string]string{}, Escalated: map[string]string{}, Rejected: map[string]bool{}}
		}
	}
	for _, e := range all {
		t := out[e.Msg.Thread]
		if t == nil || e.Msg.Type == message.TypeProposal || !t.isParty(e.From) {
			continue
		}
		t.Entries = append(t.Entries, e)
		d := e.Msg.Decision
		switch e.Msg.Type {
		case message.TypePosition, message.TypeReply, message.TypeQuestion:
			if t.State == Open || t.State == Initialed || t.State == Escalated {
				t.State = Discuss
			}
			if e.Msg.Type == message.TypePosition {
				t.Accords = map[string]string{} // any new position reopens the question
				t.Escalated = map[string]string{}
				if t.State != Rejected && t.State != Withdrawn {
					t.State = Discuss
				}
			}
		case message.TypeAccord:
			if d != nil && t.HasOption(d.Option) && d.TermsHash == TermsHash(t.ID, t.Proposal, d.Option) {
				t.Accords[e.From] = d.Option
			}
		case message.TypeRatify:
			if d != nil && t.HasOption(d.Option) && d.TermsHash == TermsHash(t.ID, t.Proposal, d.Option) {
				t.Ratified[e.From] = d.Option
			}
		case message.TypeEscalate:
			t.Escalated[e.From] = e.Msg.Body
			if t.State != Ratified {
				t.State = Escalated
			}
		case message.TypeReject:
			t.Rejected[e.From] = true
			t.State = Rejected
		case message.TypeReopen:
			t.Accords, t.Ratified = map[string]string{}, map[string]string{}
			t.Escalated, t.Rejected = map[string]string{}, map[string]bool{}
			t.State = Discuss
		case message.TypeWithdraw:
			if e.From == t.Opener {
				t.State = Withdrawn
			}
		}
	}
	for _, t := range out {
		t.settle()
	}
	return out
}

// settle computes initialed / ratified from the per-party maps.
func (t *Thread) settle() {
	if t.State == Withdrawn || t.State == Rejected {
		return
	}
	same := func(m map[string]string) (string, bool) {
		opt := ""
		for _, p := range t.Proposal.Parties {
			o, ok := m[p]
			if !ok {
				return "", false
			}
			if opt != "" && o != opt {
				return "", false
			}
			opt = o
		}
		return opt, opt != ""
	}
	if opt, ok := same(t.Ratified); ok {
		if acc, ok2 := same(t.Accords); ok2 && acc != opt {
			return // humans ratified something the envoys did not initial: not a settled accord
		}
		t.State, t.Option, t.TermsHash = Ratified, opt, TermsHash(t.ID, t.Proposal, opt)
		return
	}
	if opt, ok := same(t.Accords); ok {
		t.State, t.Option, t.TermsHash = Initialed, opt, TermsHash(t.ID, t.Proposal, opt)
	}
}

func partyOf(p *message.Proposal, dev string) bool {
	for _, x := range p.Parties {
		if x == dev {
			return true
		}
	}
	return false
}

// Name returns a display name for a device.
func (t *Thread) Name(dev string) string {
	if n := t.Names[dev]; n != "" {
		return n
	}
	if len(dev) > 8 {
		dev = dev[:8]
	}
	return message.Clean(dev)
}

// Last returns the most recent entry.
func (t *Thread) Last() Entry { return t.Entries[len(t.Entries)-1] }

// MyPositions counts my envoy's positions.
func (t *Thread) MyPositions() int {
	n := 0
	for _, e := range t.Entries {
		if e.Mine && e.Msg.Type == message.TypePosition {
			n++
		}
	}
	return n
}

// PeerPositions returns the latest position of each other party.
func (t *Thread) PeerPositions() map[string]*message.Position {
	out := map[string]*message.Position{}
	for _, e := range t.Entries {
		if !e.Mine && e.Msg.Type == message.TypePosition {
			out[e.From] = e.Msg.Position
		}
	}
	return out
}

// MyLastPosition returns my latest position, if any.
func (t *Thread) MyLastPosition() *message.Position {
	var p *message.Position
	for _, e := range t.Entries {
		if e.Mine && e.Msg.Type == message.TypePosition {
			p = e.Msg.Position
		}
	}
	return p
}

// NewInboundSinceMine reports whether a peer wrote something after my last message in the thread.
func (t *Thread) NewInboundSinceMine() bool { return len(t.Entries) > 0 && !t.Last().Mine }

// NeedsHuman reports whether this thread is waiting on me (the human), and why.
func (t *Thread) NeedsHuman(me string) (bool, string) {
	if !t.isParty(me) {
		return false, ""
	}
	switch t.State {
	case Initialed:
		if _, ok := t.Ratified[me]; !ok {
			return true, "an accord was initialed by the envoys and waits for your ratification"
		}
	case Escalated:
		if _, ok := t.Escalated[me]; ok {
			return true, "your envoy escalated this thread to you"
		}
		return true, "a peer's envoy escalated this thread"
	case Ratified, Rejected, Withdrawn:
		return false, ""
	}
	return false, ""
}

// Sorted returns threads, newest activity first.
func Sorted(m map[string]*Thread) []*Thread {
	var ts []*Thread
	for _, t := range m {
		ts = append(ts, t)
	}
	sort.Slice(ts, func(i, j int) bool { return message.TSLess(ts[j].Last().TS, ts[i].Last().TS) })
	return ts
}

// DecisionMessage builds an accord / ratify / reject for a thread. Only the human CLI may build a
// ratify (role "human"); the envoy engine builds accords (role "envoy").
func DecisionMessage(t *Thread, typ, role, option, note string) *message.Message {
	d := &message.Decision{Option: option, Note: note}
	if typ != message.TypeReject {
		d.TermsHash = TermsHash(t.ID, t.Proposal, option)
	}
	var to []string
	for _, p := range t.Proposal.Parties {
		to = append(to, p)
	}
	return &message.Message{Type: typ, Role: role, Thread: t.ID, To: to, Decision: d}
}
