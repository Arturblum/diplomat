package envoy

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/design"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/outbound"
	"github.com/Arturblum/agent-diplomat/internal/store"
	"github.com/Arturblum/agent-diplomat/internal/threads"
)

// Charter ranks arguments. Both envoys run under the same fixed charter (never taken from a peer).
// Lower rank wins: the client's requirements beat ADRs, which beat conventions, and so on.
var Charter = map[string]int{"spec": 1, "adr": 2, "convention": 3, "cost": 4, "sequencing": 5}

// VArg is an argument whose references Diplomat has checked against local ground truth.
type VArg struct {
	Criterion string
	Claim     string
	Refs      []string
	Verified  bool
}

// PeerPos is a peer's latest position with verified arguments.
type PeerPos struct {
	Device string
	Name   string
	Option string
	Args   []VArg
	Asks   []string
}

// Input is everything a brain may look at for one thread. Nothing in it is executable.
type Input struct {
	Thread       *threads.Thread
	Me           string
	MyName       string
	Topic        string
	Mandate      Mandate
	Instructions string
	MyItem       *message.DesignItem
	ADRs         []design.ADR
	Specs        map[string]string
	MyRounds     int
	Peers        []PeerPos
	MyLast       *message.Position
}

// Action is a brain's decision. The engine applies it only through the mandate gate.
type Action struct {
	Kind        string // position | accord | escalate | wait
	Option      string
	Arguments   []message.Argument
	Concessions []string
	Asks        []string
	Reason      string
	Concede     bool // accord that concedes to a peer's option: a conceding position is posted first
}

// Brain decides what to do in a thread. ScriptedBrain is deterministic (tests, demo); ClaudeBrain
// runs a headless agent with no tools.
type Brain interface {
	Decide(in Input) (Action, error)
}

// Engine runs the envoy for one developer.
type Engine struct {
	Dev          *identity.Device
	Home         *store.Home
	Repo         *store.Repo
	Sender       *outbound.Sender
	Brain        Brain
	Mandate      Mandate
	ADRs         []design.ADR
	Specs        map[string]string
	MyItems      []message.DesignItem
	Instructions map[string]string // thread id -> the developer's private instructions
	Now          func() time.Time
}

// Verifier is a brain whose adapter must be checked before each run. An unverified adapter
// refuses to run (THREAT_MODEL §6.8).
type Verifier interface {
	Verify() error
}

// Report is what one run did.
type Report struct {
	Actions     []string
	Escalations []string
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) verify(args []message.Argument) []VArg {
	adrs := map[string]bool{}
	for _, a := range e.ADRs {
		adrs[a.ID] = true
	}
	var out []VArg
	for _, a := range args {
		v := VArg{Criterion: a.Criterion, Claim: a.Claim, Refs: a.Refs, Verified: true}
		switch a.Criterion {
		case "spec", "adr":
			if len(a.Refs) == 0 {
				v.Verified = false
			}
			for _, r := range a.Refs {
				if a.Criterion == "adr" && !adrs[r] {
					v.Verified = false
				}
				if a.Criterion == "spec" {
					if _, ok := e.Specs[r]; !ok {
						v.Verified = false
					}
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// keepVerified drops arguments whose references cannot be verified: an unverifiable claim about a
// higher-ranked criterion is how a peer would try to out-argue an honest envoy.
func (e *Engine) keepVerified(args []message.Argument) []message.Argument {
	var out []message.Argument
	for i, v := range e.verify(args) {
		if v.Verified {
			out = append(out, args[i])
		}
	}
	return out
}

// Run processes every thread that is waiting on this developer's envoy once.
func (e *Engine) Run(all map[string]*threads.Thread) (*Report, error) {
	rep := &Report{}
	if e.Mandate.Autonomy == AutonomyOff {
		return rep, nil
	}
	if n := e.Repo.RateAdd("envoy-runs", e.now()); n > e.Mandate.Budget.MaxRunsPerDay {
		return rep, fmt.Errorf("envoy run budget (%d per day) exhausted", e.Mandate.Budget.MaxRunsPerDay)
	}
	me := e.Dev.Card.DeviceID
	ids := make([]string, 0, len(all))
	for id := range all {
		ids = append(ids, id)
	}
	sort.Strings(ids) // deterministic order
	var todo []*threads.Thread
	for _, id := range ids {
		t := all[id]
		if !contains(t.Proposal.Parties, me) {
			continue
		}
		switch t.State {
		case threads.Ratified, threads.Rejected, threads.Withdrawn, threads.Escalated:
			continue
		}
		if _, done := t.Accords[me]; done {
			continue // already initialed; a new position from anyone clears accords and wakes us again
		}
		if t.Last().Mine && t.MyPositions() > 0 {
			continue // nothing new since I last spoke
		}
		todo = append(todo, t)
	}
	if len(todo) == 0 {
		return rep, nil
	}
	if v, ok := e.Brain.(Verifier); ok { // checked only when a model call is about to happen
		if err := v.Verify(); err != nil {
			return rep, err
		}
	}
	for _, t := range todo {
		if err := e.runThread(t, rep); err != nil {
			rep.Actions = append(rep.Actions, fmt.Sprintf("thread %.8s: %v", t.ID, err))
		}
	}
	return rep, nil
}

func (e *Engine) runThread(t *threads.Thread, rep *Report) error {
	me := e.Dev.Card.DeviceID
	in := Input{Thread: t, Me: me, MyName: e.Dev.Card.Name, Topic: t.Proposal.Topic, Mandate: e.Mandate, Instructions: e.Instructions[t.ID],
		ADRs: e.ADRs, Specs: e.Specs, MyRounds: t.MyPositions(), MyLast: t.MyLastPosition()}
	for _, it := range e.MyItems {
		it := it
		if it.Topic == t.Proposal.Topic {
			in.MyItem = &it
		}
	}
	for dev, p := range t.PeerPositions() {
		in.Peers = append(in.Peers, PeerPos{Device: dev, Name: t.Name(dev), Option: p.Option, Args: e.verify(p.Arguments), Asks: p.Asks})
	}
	sort.Slice(in.Peers, func(i, j int) bool { return in.Peers[i].Device < in.Peers[j].Device })

	cap := e.Mandate.Budget.MaxBrainCallsPerDay
	if cap == 0 {
		cap = 60
	}
	if n := e.Repo.RateAdd("envoy-brain-calls", e.now()); n > cap {
		return fmt.Errorf("envoy model-call budget (%d per day) exhausted", cap)
	}
	act, err := e.Brain.Decide(in)
	if err != nil {
		return err
	}
	// A deadlock is an escalation, whatever the brain wants.
	if act.Kind == "position" && in.MyRounds >= e.Mandate.Budget.MaxRounds {
		act = Action{Kind: "escalate", Reason: fmt.Sprintf("no agreement after %d rounds", in.MyRounds)}
	}
	others := without(t.Proposal.Parties, me)
	switch act.Kind {
	case "wait", "":
		return nil
	case "position":
		return e.post(t, others, e.positionMsg(t, act, in.MyRounds+1), rep, "position on "+act.Option)
	case "accord":
		if ok, why := e.Mandate.MayInitial(t.Proposal.Topic, in.MyRounds); !ok {
			return e.escalate(t, others, "cannot initial: "+why, rep)
		}
		// The topic label is chosen by whoever opened the thread, so it proves nothing by itself:
		// the envoy may only settle a topic my developer has a LOCAL stake in (their own confirmed design item,
		// or an accepted ADR on it). A proposal that merely carries a permitted label escalates.
		if !e.localStake(t.Proposal.Topic) {
			return e.escalate(t, others, "cannot initial: the topic "+t.Proposal.Topic+" is not one your developer has a confirmed design item or an accepted ADR on", rep)
		}
		if !t.HasOption(act.Option) {
			return fmt.Errorf("brain chose an unknown option %q", act.Option)
		}
		if act.Concede {
			if err := e.post(t, others, e.positionMsg(t, act, in.MyRounds+1), rep, "concession to "+act.Option); err != nil {
				return err
			}
		}
		m := &message.Message{Type: message.TypeAccord, Role: "envoy", Thread: t.ID, To: others,
			Decision: &message.Decision{Option: act.Option, TermsHash: threads.TermsHash(t.ID, t.Proposal, act.Option), Note: trim(act.Reason, 300)}}
		return e.post(t, others, m, rep, "initialed option "+act.Option)
	case "escalate":
		return e.escalate(t, others, act.Reason, rep)
	}
	return fmt.Errorf("unknown action %q", act.Kind)
}

// localStake reports whether the topic is backed by local evidence.
func (e *Engine) localStake(topic string) bool {
	if topic == "" {
		return false
	}
	for _, it := range e.MyItems {
		if it.Topic == topic {
			return true
		}
	}
	for _, a := range e.ADRs {
		if a.Status == "accepted" && a.MatchesTopic(topic) {
			return true
		}
	}
	return false
}

func (e *Engine) positionMsg(t *threads.Thread, a Action, round int) *message.Message {
	return &message.Message{Type: message.TypePosition, Thread: t.ID, To: without(t.Proposal.Parties, e.Dev.Card.DeviceID),
		Position: &message.Position{Option: a.Option, Arguments: e.keepVerified(a.Arguments), Concessions: a.Concessions, Asks: a.Asks, Round: round}}
}

func (e *Engine) escalate(t *threads.Thread, others []string, reason string, rep *Report) error {
	m := &message.Message{Type: message.TypeEscalate, Thread: t.ID, To: others, Body: trim(reason, 300)}
	rep.Escalations = append(rep.Escalations, fmt.Sprintf("%.8s: %s", t.ID, reason))
	return e.post(t, others, m, rep, "escalated: "+trim(reason, 80))
}

func (e *Engine) post(t *threads.Thread, others []string, m *message.Message, rep *Report, what string) error {
	m.To = others
	res, err := e.Sender.Send(m)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	_ = res
	rep.Actions = append(rep.Actions, fmt.Sprintf("thread %.8s: %s", t.ID, what))
	return nil
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

func without(xs []string, x string) []string {
	var out []string
	for _, y := range xs {
		if y != x {
			out = append(out, y)
		}
	}
	return out
}

func trim(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}
