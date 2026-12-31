// Package syncer ties transport and pipeline together: fetch every peer's refs, run each new
// envelope through the inbound pipeline, and push anything queued locally.
package syncer

import (
	"errors"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/envelope"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/inbound"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/pouch"
	"github.com/Arturblum/agent-diplomat/internal/store"
)

// Report summarises one sync.
type Report struct {
	Outcomes   []inbound.Outcome
	FetchError error // non-nil when the remote was unreachable; local state is unchanged
	PushError  error
}

// Count returns how many outcomes had the given status.
func (r *Report) Count(status string) int {
	n := 0
	for _, o := range r.Outcomes {
		if o.Status == status {
			n++
		}
	}
	return n
}

// Sync performs one fetch → process → push cycle.
func Sync(dev *identity.Device, home *store.Home, repo *store.Repo, repoID string, g *pouch.Git, now func() time.Time) (*Report, error) {
	if home.Quiet() {
		return nil, errors.New("quiet mode is on: sync is disabled")
	}
	unlock, err := repo.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	rep := &Report{}
	have := map[string]uint64{}
	for d, c := range repo.Cursors() {
		have[d] = c.Seq
	}
	allow := map[string]bool{}
	if ps, perr := home.Peers(); perr == nil {
		for _, p := range ps {
			if !p.Revoked && p.Trust[repoID] >= message.TrustObserve {
				allow[p.Card.DeviceID] = true
			}
		}
	}
	items, err := g.Fetch(dev.Card.DeviceID, have, allow)
	if err != nil {
		rep.FetchError = err
		repo.Audit("sync-fetch-failed", err.Error())
	}
	pipe := &inbound.Pipeline{Dev: dev, Home: home, Repo: repo, RepoID: repoID, Now: now}
	stuck := map[string]bool{} // senders with a message we could not store: the rest of their chain waits
	for _, it := range items {
		if it.Kind == envelope.KindLog && stuck[it.Device] {
			continue
		}
		o := pipe.Process(it.Device, it.Kind, it.Raw)
		if it.Kind == envelope.KindLog && o.Status == inbound.Failed {
			stuck[it.Device] = true
		}
		rep.Outcomes = append(rep.Outcomes, o)
	}
	rep.PushError = g.Push(dev.Card.DeviceID)
	if rep.PushError != nil {
		repo.Audit("sync-push-failed", rep.PushError.Error())
	}
	return rep, nil
}
