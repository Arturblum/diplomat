// Package app wires the building blocks together for the CLI, the hooks and the MCP server.
package app

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/brief"
	"github.com/Arturblum/agent-diplomat/internal/design"
	"github.com/Arturblum/agent-diplomat/internal/envoy"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/outbound"
	"github.com/Arturblum/agent-diplomat/internal/policy"
	"github.com/Arturblum/agent-diplomat/internal/pouch"
	"github.com/Arturblum/agent-diplomat/internal/store"
	"github.com/Arturblum/agent-diplomat/internal/surfaces"
	"github.com/Arturblum/agent-diplomat/internal/syncer"
	"github.com/Arturblum/agent-diplomat/internal/threads"
)

// App is one developer's Diplomat context for one repository.
type App struct {
	Dir    string
	Home   *store.Home
	Dev    *identity.Device
	Git    *pouch.Git
	RepoID string
	Repo   *store.Repo
	Set    store.Settings
	Sender *outbound.Sender
	Now    func() time.Time
}

// Load opens the developer's home and the repository containing dir.
func Load(dir string) (*App, error) {
	home, err := store.Open(store.DefaultDir())
	if err != nil {
		return nil, err
	}
	dev, err := identity.Load(home.Dir)
	if err != nil {
		return nil, err
	}
	hooks, err := pouch.EnsureNoHooksDir(home.Dir)
	if err != nil {
		return nil, err
	}
	probe := pouch.New(dir, "", "", hooks)
	top, err := probe.Out("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, errors.New("not inside a git repository")
	}
	top = strings.TrimSpace(top)
	a := &App{Dir: top, Home: home, Dev: dev}
	g := pouch.New(top, "", "", hooks)
	a.RepoID, err = g.RepoID()
	if err != nil {
		return nil, err
	}
	if a.Repo, err = home.Repo(a.RepoID); err != nil {
		return nil, err
	}
	a.Set = a.Repo.Settings()
	a.Git = pouch.New(top, a.Set.Remote, a.Set.RemotePrefix, hooks)
	a.Sender = &outbound.Sender{Dev: dev, Home: home, Repo: a.Repo, RepoID: a.RepoID, Git: a.Git}
	return a, nil
}

func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// Names maps device ids to display names (including mine).
func (a *App) Names() map[string]string {
	m := map[string]string{a.Dev.Card.DeviceID: a.Dev.Card.Name}
	ps, _ := a.Home.Peers()
	for _, p := range ps {
		m[p.Card.DeviceID] = p.Card.Name
	}
	return m
}

// Sync fetches, processes and pushes.
func (a *App) Sync() (*syncer.Report, error) {
	return syncer.Sync(a.Dev, a.Home, a.Repo, a.RepoID, a.Git, a.Now)
}

// ---- design items (mine) ----

// StoredItem is one of my own design items with its confirmation state.
type StoredItem struct {
	Item        message.DesignItem `json:"item"`
	Confirmed   bool               `json:"confirmed"`
	RecordedBy  string             `json:"recordedBy"` // human | agent
	RecordedAt  string             `json:"recordedAt"`
	ConfirmedAt string             `json:"confirmedAt,omitempty"`
}

// Items returns my stored design items.
func (a *App) Items() []StoredItem {
	var its []StoredItem
	_ = a.Repo.Load("design_items", &its)
	return its
}

// RecordItem stores or replaces my item for a topic. Items recorded by the human are confirmed;
// items recorded by an agent stay private until the human confirms them (THREAT_MODEL §4.4).
func (a *App) RecordItem(it message.DesignItem, by string) error {
	probe := &message.Message{Design: []message.DesignItem{it}, To: []string{"x"}, Type: message.TypeFYI}
	if _, err := message.Validate(probe, message.Policy{}); err != nil {
		return err
	}
	its := a.Items()
	rec := StoredItem{Item: probe.Design[0], Confirmed: by == "human", RecordedBy: by, RecordedAt: a.now().UTC().Format(time.RFC3339)}
	if rec.Confirmed {
		rec.ConfirmedAt = rec.RecordedAt
	}
	replaced := false
	for i := range its {
		if its[i].Item.Topic == it.Topic {
			if its[i].Confirmed && by != "human" {
				rec.Confirmed, rec.ConfirmedAt = false, "" // an agent edit un-confirms: the human re-approves what is shared
			}
			its[i], replaced = rec, true
		}
	}
	if !replaced {
		its = append(its, rec)
	}
	return a.Repo.Save("design_items", its)
}

// ConfirmItem is a human action: it makes an item shareable.
func (a *App) ConfirmItem(topic string) error {
	its := a.Items()
	for i := range its {
		if its[i].Item.Topic == topic {
			its[i].Confirmed, its[i].ConfirmedAt = true, a.now().UTC().Format(time.RFC3339)
			return a.Repo.Save("design_items", its)
		}
	}
	return fmt.Errorf("no design item on topic %q", topic)
}

// MyItems returns my items; sharedOnly restricts to what peers may see.
func (a *App) MyItems(sharedOnly bool) []message.DesignItem {
	var out []message.DesignItem
	for _, s := range a.Items() {
		if sharedOnly && (!s.Confirmed || (s.Item.Status == "exploring" && !a.Set.Share.ShareExploring)) {
			continue
		}
		out = append(out, s.Item)
	}
	return out
}

// ---- context for envoys and forecasts ----

// ADRs indexes accepted decisions from the reviewed default branch.
func (a *App) ADRs() []design.ADR { return design.LoadADRs(a.Git, a.Git.DefaultRef()) }

// Specs reads the spec documents the envoy may cite, from the default branch.
func (a *App) Specs() map[string]string {
	out := map[string]string{}
	ref := a.Git.DefaultRef()
	lst, err := a.Git.Out("ls-tree", "-r", "--name-only", ref)
	if err != nil {
		return out
	}
	for _, p := range strings.Fields(lst) {
		if len(out) >= 20 || !policy.Match(a.Set.Specs, p) || !a.Set.Share.PathAllowed(p) {
			continue
		}
		if body, err := a.Git.Out("show", ref+":"+p); err == nil && len(body) <= 64<<10 {
			out[p] = body
		}
	}
	return out
}

// Threads derives every negotiation thread.
func (a *App) Threads() map[string]*threads.Thread {
	in, _ := a.Repo.Inbox()
	sent, _ := a.Repo.SentAll()
	return threads.Build(a.Dev.Card.DeviceID, in, sent, a.Names())
}

// FindThread resolves a thread id prefix.
func (a *App) FindThread(prefix string) (*threads.Thread, error) {
	var found *threads.Thread
	for id, t := range a.Threads() {
		if strings.HasPrefix(id, prefix) {
			if found != nil {
				return nil, errors.New("ambiguous thread id prefix")
			}
			found = t
		}
	}
	if found == nil || len(prefix) < 6 {
		return nil, errors.New("no such thread (use at least 6 characters of its id)")
	}
	return found, nil
}

// PeerViews builds what I know about each teammate's current work: their latest beacon plus their
// latest intent. Only validated, grammar-checked fields are used for matching.
func (a *App) PeerViews() []design.Peer {
	byDev := map[string]*design.Peer{}
	get := func(dev, name string) *design.Peer {
		if byDev[dev] == nil {
			byDev[dev] = &design.Peer{Device: dev, Name: name, State: "active"}
		}
		return byDev[dev]
	}
	for _, p := range a.Repo.Presence() {
		v := get(p.From, p.FromName)
		v.Branch, v.State = p.Msg.Beacon.Branch, p.Msg.Beacon.State
		v.Surfaces = append(v.Surfaces, p.Msg.Beacon.Surfaces...)
		v.Items = append(v.Items, p.Msg.Design...)
		if t, err := time.Parse(time.RFC3339Nano, p.TS); err == nil && a.now().Sub(t) > 24*time.Hour {
			v.Stale = true
		}
	}
	in, _ := a.Repo.Inbox()
	latest := map[string]store.Record{}
	for _, r := range in {
		if r.Msg.Type != message.TypeIntent {
			continue
		}
		if exp, err := time.Parse(time.RFC3339Nano, r.Msg.Intent.Expires); err == nil && a.now().After(exp) {
			delete(latest, r.From) // an expired intent no longer describes their work
			continue
		}
		latest[r.From] = r
	}
	for dev, r := range latest {
		v := get(dev, r.FromName)
		v.Surfaces = append(v.Surfaces, r.Msg.Intent.Surfaces...)
		v.Items = append(v.Items, r.Msg.Design...)
		if r.Msg.Intent.Branch != "" && v.Branch == "" {
			v.Branch = r.Msg.Intent.Branch
		}
	}
	var out []design.Peer
	for _, v := range byDev {
		out = append(out, *v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Device < out[j].Device })
	return out
}

// briefCursor remembers when and at which default-branch commit the last brief was made.
type briefCursor struct {
	At  string `json:"at"`
	SHA string `json:"sha"`
}

func (a *App) upstream(cur briefCursor) (*design.Peer, string) {
	def := a.Git.DefaultRef()
	if def == "HEAD" {
		return nil, ""
	}
	sha := ""
	if o, err := a.Git.Out("rev-parse", def); err == nil {
		sha = strings.TrimSpace(o)
	}
	base := cur.SHA
	if base == "" || sha == base {
		if base == sha && sha != "" {
			return nil, sha
		}
		if mb, err := a.Git.Out("merge-base", "HEAD", def); err == nil {
			base = strings.TrimSpace(mb)
		}
	}
	if base == "" || base == sha {
		return nil, sha
	}
	out, err := a.Git.Out("diff", "-U0", "--no-color", "--no-ext-diff", "--no-renames", base+".."+def)
	if err != nil {
		return nil, sha
	}
	var allowed []surfaces.FileDiff
	for _, f := range surfaces.ParseDiff(out) {
		if f.Path != "" && a.Set.Share.PathAllowed(f.Path) {
			allowed = append(allowed, f)
		}
	}
	return &design.Peer{Device: "upstream", Name: "main", State: "active", Surfaces: surfaces.Detect(allowed, nil)}, sha
}

// Forecast computes ranked conflicts between my current work and everyone else's.
func (a *App) Forecast() ([]design.Conflict, *surfaces.WorkingSet, error) {
	ws, err := surfaces.Compute(a.Git, a.Set.Share)
	if err != nil {
		return nil, nil, err
	}
	var cur briefCursor
	_ = a.Repo.Load("brief_cursor", &cur)
	peers := a.PeerViews()
	if up, _ := a.upstream(cur); up != nil {
		peers = append(peers, *up)
	}
	me := design.Mine{Surfaces: ws.Surfaces, Items: a.MyItems(false), Contents: ws.Contents}
	return design.Forecast(me, peers, a.ADRs()), ws, nil
}

// Brief builds the personal impact brief. When update is true the cursor advances.
func (a *App) Brief(update bool) (string, brief.Brief, error) {
	cs, _, err := a.Forecast()
	if err != nil {
		return "", brief.Brief{}, err
	}
	var cur briefCursor
	_ = a.Repo.Load("brief_cursor", &cur)
	_, sha := a.upstream(cur)
	var treaties []string
	baseline := cur.SHA
	if baseline == "" { // first brief: everything decided on the default branch since I branched off
		if mb, err := a.Git.Out("merge-base", "HEAD", a.Git.DefaultRef()); err == nil {
			baseline = strings.TrimSpace(mb)
		}
	}
	if baseline != "" && sha != "" && baseline != sha {
		if out, err := a.Git.Out("diff", "--name-status", "--no-renames", baseline+".."+a.Git.DefaultRef(), "--", "docs/decisions"); err == nil {
			for _, l := range strings.Split(out, "\n") {
				if f := strings.Fields(l); len(f) == 2 && f[0] == "A" && strings.HasSuffix(f[1], ".md") {
					treaties = append(treaties, f[1])
				}
			}
		}
	}
	held, _ := a.Repo.Held()
	nq := 0
	for _, h := range held {
		if cur.At == "" || message.TSLess(cur.At, h.TS) {
			nq++
		}
	}
	in := brief.Inputs{Me: a.Dev.Card.DeviceID, MyName: a.Dev.Card.Name, Threads: a.Threads(), Conflicts: cs, Treaties: treaties,
		Quarantined: nq, Since: cur.At, Now: a.now()}
	br := brief.Build(in)
	md := brief.Markdown(in, br)
	if update {
		_ = a.Repo.Save("brief_cursor", briefCursor{At: a.now().UTC().Format(time.RFC3339Nano), SHA: sha})
	}
	return md, br, nil
}

// ---- envoy ----

// Mandate loads the developer's mandate.
func (a *App) Mandate() envoy.Mandate {
	m := envoy.DefaultMandate()
	_ = a.Repo.Load("mandate", &m)
	return m
}

// SaveMandate persists the mandate (human action).
func (a *App) SaveMandate(m envoy.Mandate) error {
	if err := m.Valid(); err != nil {
		return err
	}
	return a.Repo.Save("mandate", m)
}

// Instructions returns the developer's private per-thread instructions.
func (a *App) Instructions() map[string]string {
	m := map[string]string{}
	_ = a.Repo.Load("instructions", &m)
	return m
}

// Engine builds the envoy engine with the chosen brain. It gets only the design items the developer has
// approved for sharing: an agent's unconfirmed note is not the developer's word, so it may neither be
// argued to a peer nor serve as the local evidence that permits initialing (D-022, D-023, D-027).
func (a *App) Engine(brain envoy.Brain) *envoy.Engine {
	return &envoy.Engine{Dev: a.Dev, Home: a.Home, Repo: a.Repo, Sender: a.Sender, Brain: brain, Mandate: a.Mandate(),
		ADRs: a.ADRs(), Specs: a.Specs(), MyItems: a.MyItems(true), Instructions: a.Instructions(), Now: a.Now}
}

// RunEnvoy syncs, lets the envoy act on every thread waiting for it once, and syncs again.
func (a *App) RunEnvoy(brain envoy.Brain) (*envoy.Report, error) {
	if a.Home.Quiet() {
		return nil, errors.New("quiet mode is on")
	}
	if _, err := a.Sync(); err != nil {
		return nil, err
	}
	rep, err := a.Engine(brain).Run(a.Threads())
	if err != nil {
		return rep, err
	}
	_, _ = a.Sync()
	return rep, nil
}

// Getenv is a small seam for tests.
var Getenv = os.Getenv
