// Package outbound is the pipeline everything that leaves this machine goes through:
//
//	compose → share policy (deny paths/words, private branches) → secret redaction → sanitise + caps →
//	recipients = peers whose trust permits the type → age-encrypt + sign → local commit → push → audit
package outbound

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/envelope"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/pouch"
	"github.com/Arturblum/agent-diplomat/internal/secrets"
	"github.com/Arturblum/agent-diplomat/internal/store"
)

// Sender sends messages for one device and repository.
type Sender struct {
	Dev    *identity.Device
	Home   *store.Home
	Repo   *store.Repo
	RepoID string
	Git    *pouch.Git
	Now    func() time.Time
}

// Result describes a send.
type Result struct {
	ID         string
	Recipients []string
	Redactions []string
	Dropped    []string
	PushError  error // non-nil means the message is queued locally and will be pushed by the next sync
}

func (s *Sender) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Prepare applies the share policy, redaction and sanitising, and picks recipients. It never sends.
func (s *Sender) Prepare(m *message.Message) (recips []identity.Card, redactions, dropped []string, err error) {
	if s.Home.Quiet() {
		return nil, nil, nil, errors.New("quiet mode is on: nothing is sent")
	}
	set := s.Repo.Settings()
	m.From, m.Repo, m.TS = s.Dev.Card.DeviceID, s.RepoID, s.now().UTC().Format(time.RFC3339Nano)

	// 1. share policy
	var refs []message.Ref
	for _, r := range m.Refs {
		if r.Kind == "path" && !set.Share.PathAllowed(r.Value) {
			dropped = append(dropped, "ref "+r.Value)
			continue
		}
		refs = append(refs, r)
	}
	m.Refs = refs
	filter := func(in []message.Surface) []message.Surface {
		var out []message.Surface
		for _, sf := range in {
			if sf.Kind == "file" && !set.Share.PathAllowed(sf.Key) {
				dropped = append(dropped, "surface file:"+sf.Key)
				continue
			}
			out = append(out, sf)
		}
		return out
	}
	m.Surfaces = filter(m.Surfaces)
	if m.Intent != nil {
		m.Intent.Surfaces = filter(m.Intent.Surfaces)
		if set.Share.BranchPrivate(m.Intent.Branch) {
			return nil, nil, nil, fmt.Errorf("branch %q is private and is never shared", m.Intent.Branch)
		}
	}
	if m.Beacon != nil {
		m.Beacon.Surfaces = filter(m.Beacon.Surfaces)
		if set.Share.BranchPrivate(m.Beacon.Branch) {
			return nil, nil, nil, fmt.Errorf("branch %q is private and is never shared", m.Beacon.Branch)
		}
	}
	var kept []message.DesignItem
	for _, it := range m.Design {
		if it.Status == "exploring" && !set.Share.ShareExploring {
			dropped = append(dropped, "design (exploring) "+it.Topic)
			continue
		}
		kept = append(kept, it)
	}
	m.Design = kept
	// Sanitise first (NFKC, strip zero-width/hidden characters) so that fullwidth or zero-width-split
	// secrets and deny words are scanned in the exact form the receiver will see.
	message.MapText(m, message.Clean)
	var texts []string
	message.MapText(m, func(t string) string { texts = append(texts, t); return t })
	for _, t := range texts {
		if w, bad := set.Share.DeniedWord(t); bad {
			return nil, nil, nil, fmt.Errorf("message mentions %q, which your share policy blocks", w)
		}
	}

	// 2. secret redaction (on fields, never on serialised JSON)
	var found []secrets.Finding
	message.MapText(m, func(t string) string {
		out, f := secrets.Redact(t)
		found = append(found, f...)
		return out
	})
	redactions = secrets.Kinds(found)

	// 3. recipients: peers whose trust permits this type (and targeted peers if m.To is preset)
	want := map[string]bool{}
	for _, t := range m.To {
		want[t] = true
	}
	if m.Type == message.TypeProposal && m.Proposal != nil {
		for _, p := range m.Proposal.Parties {
			if p != s.Dev.Card.DeviceID {
				want[p] = true
			}
		}
	}
	min := message.TypeMinTrust[m.Type]
	peers, _ := s.Home.Peers()
	m.To = nil
	for _, p := range peers {
		if p.Revoked || p.Trust[s.RepoID] < min || p.Trust[s.RepoID] < message.TrustObserve {
			continue
		}
		if len(want) > 0 && !want[p.Card.DeviceID] {
			continue
		}
		recips = append(recips, p.Card)
		m.To = append(m.To, p.Card.DeviceID)
	}
	if len(recips) == 0 {
		return nil, nil, nil, fmt.Errorf("no paired peer is trusted at a level that permits %q messages", m.Type)
	}
	if m.Type == message.TypeProposal && m.Proposal != nil {
		for _, party := range m.Proposal.Parties {
			if party == s.Dev.Card.DeviceID {
				continue
			}
			if !want[party] || !contains(m.To, party) {
				return nil, nil, nil, fmt.Errorf("party %s is not a peer trusted at negotiate level", party)
			}
		}
	}

	// 4. sanitise + caps (validates our own message the same way a receiver will)
	if _, err = message.Validate(m, message.Policy{URLHosts: set.Share.URLHosts}); err != nil {
		return nil, nil, nil, fmt.Errorf("message rejected by local validation: %w", err)
	}
	return recips, redactions, dropped, nil
}

// Send prepares, seals, records and pushes a message. Presence messages replace the device's
// presence ref; everything else appends to its pouch chain.
func (s *Sender) Send(m *message.Message) (*Result, error) {
	unlock, err := s.Repo.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	recips, redactions, dropped, err := s.Prepare(m)
	if err != nil {
		s.Repo.Audit("send-refused", fmt.Sprintf("type=%s: %v", m.Type, err))
		return nil, err
	}
	inner, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	own := s.Repo.Own()
	hdr := envelope.Header{TS: m.TS, Repo: s.RepoID}
	kind := "pouch"
	if m.Type == message.TypeBeacon {
		kind = "presence"
		hdr.Kind, hdr.Seq = envelope.KindPresence, own.PresenceSeq+1
	} else {
		hdr.Kind, hdr.Seq, hdr.Prev = envelope.KindLog, own.Seq+1, own.LastID
	}
	env, err := envelope.Seal(s.Dev, recips, hdr, inner)
	if err != nil {
		return nil, err
	}
	raw, _ := envelope.Encode(env)
	if err := s.Git.Commit(kind, s.Dev.Card.DeviceID, hdr.Seq, raw, s.Dev.Card); err != nil {
		return nil, err
	}
	if kind == "presence" {
		own.PresenceSeq = hdr.Seq
	} else {
		own.Seq, own.LastID = hdr.Seq, env.ID
		_ = s.Repo.AppendSent(store.Sent{ID: env.ID, TS: m.TS, Msg: m})
	}
	_ = s.Repo.SaveOwn(own)
	s.Repo.Audit("send", fmt.Sprintf("type=%s id=%.12s to=%d redactions=%v dropped=%v", m.Type, env.ID, len(recips), redactions, dropped))
	res := &Result{ID: env.ID, Recipients: m.To, Redactions: redactions, Dropped: dropped}
	res.PushError = s.Git.Push(s.Dev.Card.DeviceID)
	return res, nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if strings.EqualFold(x, y) {
			return true
		}
	}
	return false
}
