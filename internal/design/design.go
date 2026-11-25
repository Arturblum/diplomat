// Package design indexes recorded decisions (ADRs / treaties) and ranks conflicts by meaning:
// design vs design, design vs ADR, breaking dependencies, drift, then additive and overlap.
// Internal-only changes never interrupt anyone (ARCHITECTURE §7). Everything here is deterministic.
package design

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/policy"
	"github.com/Arturblum/agent-diplomat/internal/pouch"
	"github.com/Arturblum/agent-diplomat/internal/surfaces"
)

// ADR is an indexed decision record. Only ADRs with status "accepted" govern anything.
type ADR struct {
	ID         string
	Title      string
	Status     string
	Topics     []string
	Governs    []string
	Supersedes []string
	Path       string
}

var (
	listRe = regexp.MustCompile(`^\[(.*)\]$`)
	idRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-]{0,30}$`)
)

func parseList(v string) []string {
	v = strings.TrimSpace(v)
	if m := listRe.FindStringSubmatch(v); m != nil {
		v = m[1]
	}
	var out []string
	for _, p := range strings.Split(v, ",") {
		p = strings.Trim(strings.TrimSpace(p), `"'`)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParseADR reads MADR-style front matter. Unknown keys are ignored. Returns false if there is no valid id.
func ParseADR(path, text string) (ADR, bool) {
	a := ADR{Path: path, Status: "accepted"}
	lines := strings.Split(text, "\n")
	if len(lines) > 1 && strings.TrimSpace(lines[0]) == "---" {
		for _, l := range lines[1:] {
			if strings.TrimSpace(l) == "---" {
				break
			}
			k, v, ok := strings.Cut(l, ":")
			if !ok {
				continue
			}
			switch strings.TrimSpace(k) {
			case "id":
				a.ID = strings.Trim(strings.TrimSpace(v), `"'`)
			case "title":
				a.Title = strings.Trim(strings.TrimSpace(v), `"'`)
			case "status":
				a.Status = strings.ToLower(strings.Trim(strings.TrimSpace(v), `"'`))
			case "topics":
				a.Topics = parseList(v)
			case "governs":
				a.Governs = parseList(v)
			case "supersedes":
				a.Supersedes = parseList(v)
			}
		}
	}
	if a.ID == "" {
		if m := regexp.MustCompile(`(?:^|/)(\d{3,5})-`).FindStringSubmatch(path); m != nil {
			a.ID = "ADR-" + m[1]
		}
	}
	if a.Title == "" {
		for _, l := range lines {
			if strings.HasPrefix(l, "# ") {
				a.Title = strings.TrimSpace(l[2:])
				break
			}
		}
	}
	if !idRe.MatchString(a.ID) {
		return a, false
	}
	var topics []string
	for _, t := range a.Topics {
		if message.ValidTopic(t) {
			topics = append(topics, t)
		}
	}
	a.Topics = topics
	return a, true
}

// LoadADRs indexes docs/decisions/*.md from a git ref (normally origin/<default>: only reviewed and
// merged content is ever trusted to govern anything, never a peer's branch or message).
func LoadADRs(g *pouch.Git, ref string) []ADR {
	out, err := g.Out("ls-tree", "-r", "--name-only", ref, "--", "docs/decisions")
	if err != nil {
		return nil
	}
	var adrs []ADR
	n := 0
	for _, p := range strings.Fields(out) {
		if !strings.HasSuffix(p, ".md") || n >= 200 {
			continue
		}
		n++
		body, err := g.Out("show", ref+":"+p)
		if err != nil || len(body) > 64<<10 {
			continue
		}
		if a, ok := ParseADR(p, body); ok {
			adrs = append(adrs, a)
		}
	}
	// a superseded ADR no longer governs
	sup := map[string]bool{}
	for _, a := range adrs {
		if a.Status == "accepted" {
			for _, s := range a.Supersedes {
				sup[s] = true
			}
		}
	}
	for i := range adrs {
		if sup[adrs[i].ID] {
			adrs[i].Status = "superseded"
		}
	}
	return adrs
}

// MatchesTopic reports whether an accepted ADR covers the topic.
func (a ADR) MatchesTopic(topic string) bool {
	if a.Status != "accepted" {
		return false
	}
	for _, t := range a.Topics {
		if t == topic || policy.Glob(t).MatchString(topic) {
			return true
		}
	}
	return false
}

// itemsGovern reports whether any of the design items declares that it governs surface s.
func itemsGovern(items []message.DesignItem, s message.Surface) bool {
	for _, it := range items {
		for _, g := range it.Governs {
			if policy.Glob(g).MatchString(s.Kind+":"+s.Key) || policy.Glob(g).MatchString(s.Key) {
				return true
			}
		}
	}
	return false
}

func (a ADR) governsSurface(s message.Surface) bool {
	if a.Status != "accepted" {
		return false
	}
	for _, g := range a.Governs {
		if policy.Glob(g).MatchString(s.Kind+":"+s.Key) || policy.Glob(g).MatchString(s.Key) {
			return true
		}
	}
	return false
}

// ---- conflicts ----

// Classes of conflict.
const (
	ClassDesignVsDesign = "design-vs-design"
	ClassDesignVsADR    = "design-vs-adr"
	ClassBreakingDep    = "breaking-dependency"
	ClassDrift          = "drift"
	ClassAdditive       = "additive"
	ClassOverlap        = "overlap"
	ClassUnrecorded     = "unrecorded-decision"
)

// decisionKinds are surface kinds whose addition is architecture-significant (ARCHITECTURE §7.2):
// a new dependency, table or migration, or infrastructure resource.
var decisionKinds = map[string]bool{"dependency": true, "schema": true, "infra": true}

// Levels.
const (
	Interrupt  = "interrupt"
	Brief      = "brief"
	Suppressed = "suppressed"
)

// Peer is what I know about one teammate's current work.
type Peer struct {
	Device   string
	Name     string
	Branch   string
	State    string // active | idle | merged
	Stale    bool
	Surfaces []message.Surface
	Items    []message.DesignItem
}

// Mine is my own current work.
type Mine struct {
	Surfaces []message.Surface
	Items    []message.DesignItem
	Contents map[string]string
}

// Conflict is a candidate with evidence. Summary is built only from identifiers, never peer prose;
// Theirs holds peer text and must be fenced when shown.
type Conflict struct {
	Class   string
	Level   string
	Score   int
	Topic   string
	Peer    string
	PeerDev string
	ADR     string
	Surface *message.Surface
	Uses    []surfaces.Use
	Mine    *message.DesignItem
	Theirs  *message.DesignItem
	Summary string
}

// Key identifies a conflict for de-duplication ("one interrupt per topic per peer per day").
func (c Conflict) Key() string {
	return strings.Join([]string{c.Class, c.PeerDev, c.Topic, c.ADR, surfaceKey(c.Surface)}, "|")
}

func surfaceKey(s *message.Surface) string {
	if s == nil {
		return ""
	}
	return s.Kind + ":" + s.Key
}

var normRe = regexp.MustCompile(`[^a-z0-9]+`)

func normChoice(s string) string {
	return strings.Trim(normRe.ReplaceAllString(strings.ToLower(s), " "), " ")
}

func relationTo(it message.DesignItem, adr string) string {
	for _, r := range it.RelatesTo {
		if r.ADR == adr {
			return r.Relation
		}
	}
	return ""
}

// Forecast computes ranked conflict candidates. It never reads peer prose to decide anything:
// matching uses topics, surface keys, significance and ADR front matter only.
func Forecast(me Mine, peers []Peer, adrs []ADR) []Conflict {
	var out []Conflict
	add := func(c Conflict) { out = append(out, c) }
	mySurf := map[string]message.Surface{}
	for _, s := range me.Surfaces {
		mySurf[s.Kind+":"+s.Key] = s
	}

	// 2a. my own items against accepted ADRs
	for i := range me.Items {
		it := me.Items[i]
		for _, a := range adrs {
			if !a.MatchesTopic(it.Topic) {
				continue
			}
			switch rel := relationTo(it, a.ID); rel {
			case "follows":
			case "contradicts", "amends":
				add(Conflict{Class: ClassDesignVsADR, Level: Interrupt, Score: 95, Topic: it.Topic, ADR: a.ID, Mine: &me.Items[i],
					Summary: fmt.Sprintf("Your design on %s %s %s", it.Topic, rel, a.ID)})
			default:
				add(Conflict{Class: ClassDesignVsADR, Level: Interrupt, Score: 85, Topic: it.Topic, ADR: a.ID, Mine: &me.Items[i],
					Summary: fmt.Sprintf("Your design on %s touches the topic of %s but does not declare a relation to it", it.Topic, a.ID)})
			}
		}
	}

	for pi := range peers {
		p := peers[pi]
		if p.State == "merged" {
			continue
		}
		down := func(l string) string { // stale peers never interrupt
			if p.Stale && l == Interrupt {
				return Brief
			}
			return l
		}
		// 1. design vs design
		for ti := range p.Items {
			theirs := p.Items[ti]
			for mi := range me.Items {
				mine := me.Items[mi]
				if mine.Topic != theirs.Topic || normChoice(mine.Choice) == normChoice(theirs.Choice) {
					continue
				}
				score := 100
				if mine.Status == "adopting" && theirs.Status == "adopting" {
					score = 110
				}
				add(Conflict{Class: ClassDesignVsDesign, Level: down(Interrupt), Score: score, Topic: mine.Topic, Peer: p.Name, PeerDev: p.Device,
					Mine: &me.Items[mi], Theirs: &p.Items[ti],
					Summary: fmt.Sprintf("You and %s chose differently on %s", p.Name, mine.Topic)})
			}
			// 2b. their items against accepted ADRs. The interrupt goes to me only if I work on the same topic.
			for _, a := range adrs {
				if !a.MatchesTopic(theirs.Topic) {
					continue
				}
				rel := relationTo(theirs, a.ID)
				if rel == "follows" {
					continue
				}
				overlap := false
				for _, mine := range me.Items {
					if a.MatchesTopic(mine.Topic) {
						overlap = true
					}
				}
				lvl := Brief
				if overlap {
					lvl = Interrupt
				}
				word := "does not declare a relation to"
				if rel != "" {
					word = rel
				}
				add(Conflict{Class: ClassDesignVsADR, Level: down(lvl), Score: 80, Topic: theirs.Topic, Peer: p.Name, PeerDev: p.Device, ADR: a.ID, Theirs: &p.Items[ti],
					Summary: fmt.Sprintf("%s's design on %s %s %s", p.Name, theirs.Topic, word, a.ID)})
			}
		}
		// 3-6. surfaces
		for si := range p.Surfaces {
			s := p.Surfaces[si]
			sp := &p.Surfaces[si]
			key := s.Kind + ":" + s.Key
			_, both := mySurf[key]
			var uses []surfaces.Use
			if s.Kind != "file" {
				uses = surfaces.FindUses(me.Contents, s)
			} else if _, ok := me.Contents[s.Key]; ok {
				both = true
			}
			switch {
			case s.Sig == "breaking" && (len(uses) > 0 || (both && s.Kind != "file")):
				add(Conflict{Class: ClassBreakingDep, Level: down(Interrupt), Score: 90, Peer: p.Name, PeerDev: p.Device, Surface: sp, Uses: uses,
					Summary: fmt.Sprintf("%s is making a breaking change to %s:%s", p.Name, s.Kind, s.Key)})
			case s.Sig == "additive" && len(uses) > 0:
				add(Conflict{Class: ClassAdditive, Level: Brief, Score: 20, Peer: p.Name, PeerDev: p.Device, Surface: sp, Uses: uses,
					Summary: fmt.Sprintf("%s is adding to %s:%s, which you use", p.Name, s.Kind, s.Key)})
			case both && s.Sig != "internal":
				add(Conflict{Class: ClassOverlap, Level: Brief, Score: 30, Peer: p.Name, PeerDev: p.Device, Surface: sp,
					Summary: fmt.Sprintf("You and %s both change %s:%s", p.Name, s.Kind, s.Key)})
			case both && s.Sig == "internal":
				add(Conflict{Class: ClassOverlap, Level: Suppressed, Score: 1, Peer: p.Name, PeerDev: p.Device, Surface: sp,
					Summary: fmt.Sprintf("You and %s both edit %s (internal changes only)", p.Name, s.Key)})
			}
		}
	}

	// 4. drift: my changes inside an accepted ADR's governed area, with no declared relation to it
	for i := range me.Surfaces {
		s := me.Surfaces[i]
		if s.Sig == "internal" {
			continue
		}
		for _, a := range adrs {
			if !a.governsSurface(s) {
				continue
			}
			declared := false
			for _, it := range me.Items {
				if relationTo(it, a.ID) != "" {
					declared = true
				}
			}
			if !declared {
				level, score := Brief, 40 // ARCHITECTURE §7.4 row 3: brief, or interrupt if breaking
				if s.Sig == "breaking" {
					level, score = Interrupt, 70
				}
				add(Conflict{Class: ClassDrift, Level: level, Score: score, ADR: a.ID, Surface: &me.Surfaces[i],
					Summary: fmt.Sprintf("Your change to %s:%s is inside the area governed by %s", s.Kind, s.Key, a.ID)})
			}
		}
	}

	// 5. unrecorded decisions: an architecture-significant addition no design item or ADR covers.
	// The agent asks its developer whether to record or announce it (ARCHITECTURE §7.2).
	for i := range me.Surfaces {
		s := me.Surfaces[i]
		if !decisionKinds[s.Kind] || s.Change != "add" || itemsGovern(me.Items, s) {
			continue
		}
		governed := false
		for _, a := range adrs {
			governed = governed || a.governsSurface(s)
		}
		if !governed {
			add(Conflict{Class: ClassUnrecorded, Level: Brief, Score: 25, Surface: &me.Surfaces[i],
				Summary: fmt.Sprintf("New %s %s looks like a design decision with no design item. Ask your developer: record it (`diplomat design record`) or announce it (`diplomat intent`)?", s.Kind, s.Key)})
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return levelRank(out[i].Level) < levelRank(out[j].Level)
		}
		return out[i].Score > out[j].Score
	})
	return dedupe(out)
}

func levelRank(l string) int {
	switch l {
	case Interrupt:
		return 0
	case Brief:
		return 1
	}
	return 2
}

func dedupe(in []Conflict) []Conflict {
	seen := map[string]bool{}
	var out []Conflict
	for _, c := range in {
		k := c.Key() + "|" + c.Level
		if !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	return out
}

// Filter returns the conflicts at a level.
func Filter(cs []Conflict, level string) []Conflict {
	var out []Conflict
	for _, c := range cs {
		if c.Level == level {
			out = append(out, c)
		}
	}
	return out
}
