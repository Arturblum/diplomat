package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/outbound"
	"github.com/Arturblum/agent-diplomat/internal/surfaces"
	"github.com/Arturblum/agent-diplomat/internal/threads"
	"github.com/Arturblum/agent-diplomat/internal/treaty"
)

// beaconState is the local debounce and pause state.
type beaconState struct {
	LastHash    string `json:"lastHash"`
	LastAt      string `json:"lastAt"`
	PausedUntil string `json:"pausedUntil"`
}

// BeaconDebounce is the minimum time between beacon publications unless forced.
const BeaconDebounce = 5 * time.Minute

// PublishBeacon publishes my working set (identifiers only) to my presence ref when it changed.
func (a *App) PublishBeacon(force bool) (published bool, why string, err error) {
	if a.Home.Quiet() {
		return false, "quiet mode", nil
	}
	var st beaconState
	_ = a.Repo.Load("beacon", &st)
	if st.PausedUntil != "" {
		if t, e := time.Parse(time.RFC3339, st.PausedUntil); e == nil && a.now().Before(t) {
			return false, "beacon paused until " + st.PausedUntil, nil
		}
	}
	ws, err := a.beaconWorkingSet()
	if err != nil {
		return false, "", err
	}
	if a.Set.Share.BranchPrivate(ws.Branch) {
		return false, "branch is private", nil
	}
	b := &message.Beacon{Branch: ws.Branch, Surfaces: ws.Surfaces, State: a.workState(ws), LastActivity: a.now().UTC().Format(time.RFC3339)}
	shared := a.MyItems(true)
	h := sha256.New()
	hb, _ := json.Marshal(struct {
		B *message.Beacon
		D []message.DesignItem
	}{&message.Beacon{Branch: b.Branch, Surfaces: b.Surfaces, State: b.State}, shared})
	h.Write(hb)
	sum := hex.EncodeToString(h.Sum(nil))
	if !force {
		if sum == st.LastHash {
			return false, "unchanged", nil
		}
		if t, e := time.Parse(time.RFC3339, st.LastAt); e == nil && a.now().Sub(t) < BeaconDebounce {
			return false, "debounced", nil
		}
	}
	m := &message.Message{Type: message.TypeBeacon, Beacon: b, Design: shared}
	if _, err := a.Sender.Send(m); err != nil {
		return false, "", err
	}
	st.LastHash, st.LastAt = sum, a.now().UTC().Format(time.RFC3339)
	_ = a.Repo.Save("beacon", st)
	return true, "", nil
}

func (a *App) beaconWorkingSet() (*surfaces.WorkingSet, error) {
	return surfaces.Compute(a.Git, a.Set.Share)
}

// workState is the beacon state: "merged" once the branch's upstream was deleted on the remote
// (GitLab deletes a merged source branch, squash or not; seen after a pruning fetch), else
// "active" with changes or "idle" without. A merged branch drops out of peers' forecasts.
func (a *App) workState(ws *surfaces.WorkingSet) string {
	if ws.Branch != "" && ws.Branch != "HEAD" {
		if out, err := a.Git.Out("for-each-ref", "--format=%(upstream:track)", "refs/heads/"+ws.Branch); err == nil && strings.TrimSpace(out) == "[gone]" {
			return "merged"
		}
	}
	if len(ws.Surfaces) == 0 {
		return "idle"
	}
	return "active"
}

// BeaconPreview returns exactly what peers would see.
func (a *App) BeaconPreview() (*message.Message, error) {
	ws, err := a.beaconWorkingSet()
	if err != nil {
		return nil, err
	}
	return &message.Message{Type: message.TypeBeacon, Beacon: &message.Beacon{Branch: ws.Branch, Surfaces: ws.Surfaces, State: a.workState(ws)}, Design: a.MyItems(true)}, nil
}

// PauseBeacon pauses publishing for d (0 resumes).
func (a *App) PauseBeacon(d time.Duration) error {
	st := beaconState{}
	_ = a.Repo.Load("beacon", &st)
	if d <= 0 {
		st.PausedUntil = ""
	} else {
		st.PausedUntil = a.now().Add(d).UTC().Format(time.RFC3339)
	}
	return a.Repo.Save("beacon", st)
}

// PublishIntent announces what I am about to do, before coding.
func (a *App) PublishIntent(task, summary string, extra []message.Surface) (*outbound.Result, error) {
	ws, err := a.beaconWorkingSet()
	if err != nil {
		return nil, err
	}
	surf := append([]message.Surface{}, extra...)
	for _, s := range ws.Surfaces {
		if s.Sig != "internal" || len(surf) < 32 {
			surf = append(surf, s)
		}
	}
	if len(surf) > message.MaxSurfaces {
		surf = surf[:message.MaxSurfaces]
	}
	m := &message.Message{Type: message.TypeIntent, Intent: &message.Intent{Task: task, Summary: summary, Branch: ws.Branch, Surfaces: surf,
		Expires: a.now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)}, Design: a.MyItems(true)}
	return a.Sender.Send(m)
}

// OpenThread opens a negotiation. peers are device ids; I am always a party.
func (a *App) OpenThread(topic, question string, options []message.Option, recommended string, peers []string, adrs []string) (*outbound.Result, error) {
	parties := append([]string{a.Dev.Card.DeviceID}, peers...)
	m := &message.Message{Type: message.TypeProposal, To: peers, Proposal: &message.Proposal{Topic: topic, Question: question, Options: options,
		Recommended: recommended, Parties: parties, ADRs: adrs, Conflict: "design-vs-design"}}
	return a.Sender.Send(m)
}

// Reply posts free text in a thread: a question, or a reply to one. It goes through the outbound
// pipeline (share policy, secret redaction, caps) like every message, and never moves the thread
// toward a decision: it only reopens discussion.
func (a *App) Reply(t *threads.Thread, typ, body string) (*outbound.Result, error) {
	if typ != message.TypeReply && typ != message.TypeQuestion {
		return nil, errors.New("a thread message is a question or a reply")
	}
	if strings.TrimSpace(body) == "" {
		return nil, errors.New("the message is empty")
	}
	switch t.State {
	case threads.Ratified, threads.Rejected, threads.Withdrawn:
		return nil, fmt.Errorf("thread is %s", t.State)
	}
	var to []string
	for _, p := range t.Proposal.Parties {
		if p != a.Dev.Card.DeviceID {
			to = append(to, p)
		}
	}
	return a.Sender.Send(&message.Message{Type: typ, Thread: t.ID, To: to, Body: body})
}

// Decide sends a human ratification or rejection. It refuses unless the thread is in a state that
// permits it, and a ratification must match an initialed accord's option unless the human overrides.
func (a *App) Decide(t *threads.Thread, typ, option, note string) (*outbound.Result, error) {
	if typ != message.TypeRatify && typ != message.TypeReject {
		return nil, errors.New("only ratify and reject are human decisions")
	}
	if typ == message.TypeRatify {
		if option == "" {
			option = t.Option
		}
		if option == "" || !t.HasOption(option) {
			return nil, errors.New("choose an option of this proposal with --option")
		}
		switch t.State {
		case threads.Rejected, threads.Withdrawn, threads.Ratified:
			return nil, fmt.Errorf("thread is %s", t.State)
		}
	}
	return a.Sender.Send(threads.DecisionMessage(t, typ, "human", option, note))
}

// Reopen is the human sending their envoy back to the table with new instructions.
func (a *App) Reopen(t *threads.Thread, instructions string) error {
	in := a.Instructions()
	in[t.ID] = message.Clean(instructions)
	if err := a.Repo.Save("instructions", in); err != nil {
		return err
	}
	var to []string
	for _, p := range t.Proposal.Parties {
		to = append(to, p)
	}
	_, err := a.Sender.Send(&message.Message{Type: message.TypeReopen, Thread: t.ID, To: to, Body: "reopened by " + a.Dev.Card.Name})
	return err
}

// WriteTreaty renders a ratified thread as an ADR in docs/decisions (never committed).
func (a *App) WriteTreaty(t *threads.Thread, topic string, governs, supersedes []string) (string, error) {
	pm := map[string]identity.Card{}
	ps, _ := a.Home.Peers()
	for _, p := range ps {
		pm[p.Card.DeviceID] = p.Card
	}
	pm[a.Dev.Card.DeviceID] = a.Dev.Card
	dir := a.Dir + "/docs/decisions"
	return treaty.Write(dir, treaty.Input{Thread: t, Topic: topic, Governs: governs, Supersedes: supersedes,
		Parties: treaty.PartiesFor(t, pm), Now: a.now()})
}

// ResolvePeer finds a paired peer by name or device id prefix.
func (a *App) ResolvePeer(s string) (string, error) {
	ps, _ := a.Home.Peers()
	var hit []string
	for _, p := range ps {
		if p.Revoked {
			continue
		}
		if strings.EqualFold(p.Card.Name, s) || strings.HasPrefix(p.Card.DeviceID, strings.ToLower(s)) {
			hit = append(hit, p.Card.DeviceID)
		}
	}
	if len(hit) != 1 {
		return "", fmt.Errorf("%q matches %d paired peers", s, len(hit))
	}
	return hit[0], nil
}
