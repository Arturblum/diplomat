package envoy

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Arturblum/agent-diplomat/internal/message"
)

// ScriptedBrain is a deterministic envoy that follows the charter literally. It needs no LLM, so the
// demo and the test suite are reproducible and free. A real deployment can use ClaudeBrain instead;
// both go through the same engine and the same in-code mandate gate.
type ScriptedBrain struct{}

var normRe = regexp.MustCompile(`[^a-z0-9]+`)

func norm(s string) string {
	return strings.Trim(normRe.ReplaceAllString(strings.ToLower(s), " "), " ")
}

// myOption picks the option that matches my developer's own design choice.
func myOption(in Input) string {
	p := in.Thread.Proposal
	if in.MyItem != nil {
		c := norm(in.MyItem.Choice)
		for _, o := range p.Options {
			l := norm(o.Label)
			if c != "" && (strings.Contains(c, l) || strings.Contains(l, c) || norm(o.ID) == c) {
				return o.ID
			}
		}
	}
	if p.Recommended != "" {
		return p.Recommended
	}
	return p.Options[0].ID
}

func labelOf(in Input, option string) string {
	for _, o := range in.Thread.Proposal.Options {
		if o.ID == option {
			return o.Label
		}
	}
	return option
}

// argumentsFor gathers evidence for an option from local ground truth: ADRs my design item follows,
// spec documents that mention the option, and the cost of changing work already done.
func argumentsFor(in Input, option string) []message.Argument {
	var args []message.Argument
	label := norm(labelOf(in, option))
	for path, text := range in.Specs { // spec: the client's requirements (highest rank)
		if label != "" && strings.Contains(norm(text), label) {
			args = append(args, message.Argument{Criterion: "spec", Claim: fmt.Sprintf("The client spec requires %q.", labelOf(in, option)), Refs: []string{path}})
			break
		}
	}
	if in.MyItem != nil {
		for _, r := range in.MyItem.RelatesTo {
			if r.Relation != "follows" {
				continue
			}
			for _, a := range in.ADRs {
				if a.ID == r.ADR && a.Status == "accepted" {
					args = append(args, message.Argument{Criterion: "adr", Claim: fmt.Sprintf("%s (%s) is an accepted decision that this option follows.", a.ID, a.Title), Refs: []string{a.ID}})
				}
			}
		}
		if in.MyItem.Status == "adopting" && option == myOption(in) {
			args = append(args, message.Argument{Criterion: "cost", Claim: "Work on this option is already underway on my developer's branch; switching has a rework cost."})
		}
	}
	return args
}

func bestRank(args []VArg) int {
	best := 99
	for _, a := range args {
		if a.Verified && Charter[a.Criterion] < best {
			best = Charter[a.Criterion]
		}
	}
	return best
}

func bestRankMsg(args []message.Argument) int {
	best := 99
	for _, a := range args {
		if Charter[a.Criterion] < best {
			best = Charter[a.Criterion]
		}
	}
	return best
}

func critName(rank int) string {
	for k, v := range Charter {
		if v == rank {
			return k
		}
	}
	return "none"
}

// Decide implements the charter: defend my developer's task, rank arguments by the client's
// requirements first, concede to a higher-ranked verified argument, escalate on ties.
func (ScriptedBrain) Decide(in Input) (Action, error) {
	if in.MyLast == nil { // first move: state my position with evidence
		opt := myOption(in)
		return Action{Kind: "position", Option: opt, Arguments: argumentsFor(in, opt)}, nil
	}
	if len(in.Peers) == 0 {
		return Action{Kind: "wait"}, nil
	}
	mine := in.MyLast.Option
	var dissent *PeerPos
	for i := range in.Peers {
		if in.Peers[i].Option != mine && (dissent == nil || bestRank(in.Peers[i].Args) < bestRank(dissent.Args)) {
			dissent = &in.Peers[i]
		}
	}
	if dissent == nil { // everyone agrees with my position
		return Action{Kind: "accord", Option: mine, Reason: "all parties argue for the same option"}, nil
	}
	myRank, theirRank := bestRankMsg(in.MyLast.Arguments), bestRank(dissent.Args)
	switch {
	case theirRank < myRank:
		return Action{Kind: "accord", Option: dissent.Option, Concede: true,
			Concessions: []string{fmt.Sprintf("Conceding: %s's %s argument outranks my best (%s).", dissent.Name, critName(theirRank), critName(myRank))},
			Arguments:   nil, Reason: fmt.Sprintf("a %s argument outranks my %s argument", critName(theirRank), critName(myRank))}, nil
	case theirRank == myRank:
		return Action{Kind: "escalate", Reason: fmt.Sprintf("tie: both sides rest on %s arguments, so no criterion separates the options", critName(myRank))}, nil
	default:
		return Action{Kind: "position", Option: mine, Arguments: argumentsFor(in, mine),
			Asks: []string{fmt.Sprintf("Please weigh my %s argument above your %s argument.", critName(myRank), critName(theirRank))}}, nil
	}
}
