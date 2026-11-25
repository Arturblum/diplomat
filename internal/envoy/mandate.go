// Package envoy runs a developer's negotiator: it argues positions in threads while the developer
// is away and may INITIAL an accord within a human-set mandate. It can never ratify, change code,
// or touch the machine: the mandate is enforced here, in code, not in a prompt (ARCHITECTURE §8).
package envoy

import (
	"fmt"

	"github.com/Arturblum/agent-diplomat/internal/policy"
)

// Budget caps an envoy's activity.
type Budget struct {
	MaxRounds     int     `json:"maxRounds"`
	MaxRunsPerDay int     `json:"maxRunsPerDay"`
	MaxUSDPerRun  float64 `json:"maxUsdPerRun"`
	// MaxBrainCallsPerDay bounds model calls (each can cost money). Zero means the default of 60.
	MaxBrainCallsPerDay int `json:"maxBrainCallsPerDay"`
}

// Mandate is private to its developer and never sent to anyone.
type Mandate struct {
	Autonomy  string   `json:"autonomy"`  // off | discuss | initial
	Negotiate []string `json:"negotiate"` // topic globs the envoy may settle
	Escalate  []string `json:"escalate"`  // topic globs that always come to the human
	RedLines  []string `json:"redLines"`  // private constraints the envoy must hold
	Budget    Budget   `json:"budget"`
}

// DefaultMandate is the conservative default (D-018): it may initial, but security, auth and
// persistence topics always escalate, and anything it has no explicit permission for escalates.
func DefaultMandate() Mandate {
	return Mandate{
		Autonomy:  "initial",
		Negotiate: []string{"api/*", "naming/*", "messaging/*", "errors/*", "resilience/*"},
		Escalate:  []string{"security/*", "auth/*", "persistence/*"},
		Budget:    Budget{MaxRounds: 6, MaxRunsPerDay: 40, MaxUSDPerRun: 0.5, MaxBrainCallsPerDay: 60},
	}
}

// Valid reports whether the mandate is well formed.
func (m Mandate) Valid() error {
	switch m.Autonomy {
	case "off", "discuss", "initial":
	default:
		return fmt.Errorf("autonomy must be off, discuss or initial (got %q)", m.Autonomy)
	}
	if m.Budget.MaxRounds < 1 || m.Budget.MaxRounds > 50 || m.Budget.MaxRunsPerDay < 1 {
		return fmt.Errorf("budget out of range")
	}
	return nil
}

// MayInitial is the in-code gate for initialing an accord. A false result becomes an escalation.
func (m Mandate) MayInitial(topic string, myRounds int) (bool, string) {
	if m.Autonomy != "initial" {
		return false, fmt.Sprintf("autonomy is %q: only you can settle this", m.Autonomy)
	}
	if topic == "" {
		return false, "the proposal has no topic, so no mandate covers it"
	}
	if policy.Match(m.Escalate, topic) {
		return false, fmt.Sprintf("topic %s is on your always-escalate list", topic)
	}
	if !policy.Match(m.Negotiate, topic) {
		return false, fmt.Sprintf("topic %s is not on your negotiate list", topic)
	}
	if myRounds > m.Budget.MaxRounds {
		return false, fmt.Sprintf("more than %d rounds", m.Budget.MaxRounds)
	}
	return true, ""
}
