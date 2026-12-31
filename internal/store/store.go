// Package store keeps all local Diplomat state under DIPLOMAT_HOME as plain JSON / JSONL files:
// human-auditable, no native dependency, trivially cross-platform (D-010). Nothing here is ever synced.
package store

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/policy"
)

// Home is the per-machine state directory.
type Home struct{ Dir string }

// DefaultDir resolves DIPLOMAT_HOME or ~/.diplomat.
func DefaultDir() string {
	if d := os.Getenv("DIPLOMAT_HOME"); d != "" {
		return d
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return ".diplomat"
	}
	return filepath.Join(h, ".diplomat")
}

// Open returns a Home, creating the directory with user-only permissions.
func Open(dir string) (*Home, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Home{Dir: dir}, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return json.Unmarshal(b, v)
}

func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// appendLine adds one record. A half-written last line, left by a crash, is closed off first: gluing
// the new record to it would make both unreadable.
func appendLine(path string, v any) error { return appendRecord(path, v, false) }

// appendDurable is appendLine that also flushes to disk, so that the read position written next
// cannot survive a power cut that the record did not.
func appendDurable(path string, v any) error { return appendRecord(path, v, true) }

func appendRecord(path string, v any, flush bool) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	b = append(b, '\n')
	if st, err := f.Stat(); err != nil {
		return err
	} else if st.Size() > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, st.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			b = append([]byte{'\n'}, b...)
		}
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	if flush {
		return f.Sync()
	}
	return nil
}

func readLines[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var out []T
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 4<<20)
	for sc.Scan() {
		var v T
		if err := json.Unmarshal(sc.Bytes(), &v); err == nil {
			out = append(out, v)
		}
	}
	return out, sc.Err()
}

// ---- peers (global per machine; trust is per repo) ----

// Peer is a paired teammate device.
type Peer struct {
	Card    identity.Card  `json:"card"`
	Paired  string         `json:"paired"`
	Trust   map[string]int `json:"trust"` // repoId -> level
	Revoked bool           `json:"revoked,omitempty"`
}

// Peers loads all paired peers.
func (h *Home) Peers() ([]Peer, error) {
	var ps []Peer
	return ps, readJSON(filepath.Join(h.Dir, "peers.json"), &ps)
}

func (h *Home) savePeers(ps []Peer) error { return writeJSON(filepath.Join(h.Dir, "peers.json"), ps) }

// Peer finds a paired, non-revoked peer by device id.
func (h *Home) Peer(deviceID string) (*Peer, bool) {
	ps, _ := h.Peers()
	for i := range ps {
		if ps[i].Card.DeviceID == deviceID && !ps[i].Revoked {
			return &ps[i], true
		}
	}
	return nil, false
}

// AddPeer records a paired peer (default trust `observe` for the given repo).
func (h *Home) AddPeer(c identity.Card, repoID string) error {
	if err := identity.VerifyCard(c); err != nil {
		return err
	}
	ps, err := h.Peers()
	if err != nil {
		return err
	}
	for i := range ps {
		if ps[i].Card.DeviceID == c.DeviceID {
			if ps[i].Card.SignPub != c.SignPub || ps[i].Card.AgePub != c.AgePub {
				return errors.New("a different key is already paired under this device id")
			}
			ps[i].Revoked = false
			if repoID != "" {
				if _, ok := ps[i].Trust[repoID]; !ok {
					ps[i].Trust[repoID] = message.TrustObserve
				}
			}
			return h.savePeers(ps)
		}
	}
	for _, o := range ps {
		if !o.Revoked && strings.EqualFold(o.Card.Name, c.Name) && o.Card.DeviceID != c.DeviceID {
			return fmt.Errorf("a paired peer is already called %q: pick a distinct name (display names are self-chosen and can mimic a teammate)", c.Name)
		}
	}
	p := Peer{Card: c, Paired: time.Now().UTC().Format(time.RFC3339), Trust: map[string]int{}}
	if repoID != "" {
		p.Trust[repoID] = message.TrustObserve
	}
	return h.savePeers(append(ps, p))
}

// SetTrust sets the trust level for a peer in a repo ("*" for every repo the peer is trusted in).
func (h *Home) SetTrust(deviceID, repoID string, level int) error {
	ps, err := h.Peers()
	if err != nil {
		return err
	}
	for i := range ps {
		if ps[i].Card.DeviceID == deviceID {
			if repoID == "*" {
				for r := range ps[i].Trust {
					ps[i].Trust[r] = level
				}
			} else {
				ps[i].Trust[repoID] = level
			}
			return h.savePeers(ps)
		}
	}
	return errors.New("no such peer")
}

// TrustFor returns the peer's level in a repo (0 = blocked / unknown).
func (h *Home) TrustFor(deviceID, repoID string) int {
	p, ok := h.Peer(deviceID)
	if !ok {
		return message.TrustBlocked
	}
	return p.Trust[repoID]
}

// Quiet reports whether quiet mode (global kill switch) is on.
func (h *Home) Quiet() bool {
	_, err := os.Stat(filepath.Join(h.Dir, "QUIET"))
	return err == nil
}

// SetQuiet turns quiet mode on or off.
func (h *Home) SetQuiet(on bool) error {
	p := filepath.Join(h.Dir, "QUIET")
	if on {
		return os.WriteFile(p, []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Taint marks that peer content was surfaced to an agent session (taint guard, THREAT_MODEL §4.1).
func (h *Home) Taint() error {
	return os.WriteFile(filepath.Join(h.Dir, "TAINT"), []byte(time.Now().UTC().Format(time.RFC3339)), 0o600)
}

// Tainted reports whether peer content was surfaced within ttl.
func (h *Home) Tainted(ttl time.Duration) bool {
	st, err := os.Stat(filepath.Join(h.Dir, "TAINT"))
	return err == nil && time.Since(st.ModTime()) < ttl
}

// ClearTaint is a human action.
func (h *Home) ClearTaint() error {
	if err := os.Remove(filepath.Join(h.Dir, "TAINT")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ---- per-repo store ----

// Repo is the per-repository state.
type Repo struct {
	Dir string
	ID  string
}

// Repo opens the state for a repository id.
func (h *Home) Repo(id string) (*Repo, error) {
	d := filepath.Join(h.Dir, "repos", id)
	if err := os.MkdirAll(d, 0o700); err != nil {
		return nil, err
	}
	return &Repo{Dir: d, ID: id}, nil
}

// Settings are per-repo settings.
type Settings struct {
	Remote       string       `json:"remote"`       // default "origin"
	RemotePrefix string       `json:"remotePrefix"` // default "refs/diplomat"; fallback "refs/heads/diplomat"
	Share        policy.Share `json:"share"`
	Specs        []string     `json:"specs"` // spec globs the envoy may read
}

// Settings loads per-repo settings with defaults.
func (r *Repo) Settings() Settings {
	s := Settings{Remote: "origin", RemotePrefix: "refs/diplomat", Share: policy.Default(), Specs: []string{"docs/specs/**"}}
	_ = readJSON(filepath.Join(r.Dir, "settings.json"), &s)
	if s.Remote == "" {
		s.Remote = "origin"
	}
	if s.RemotePrefix == "" {
		s.RemotePrefix = "refs/diplomat"
	}
	return s
}

// SaveSettings persists settings.
func (r *Repo) SaveSettings(s Settings) error {
	return writeJSON(filepath.Join(r.Dir, "settings.json"), s)
}

// ---- audit log (append-only, hash-chained) ----

// AuditEntry is one line of the audit log.
type AuditEntry struct {
	TS     string `json:"ts"`
	Event  string `json:"event"`
	Detail string `json:"detail"`
	Prev   string `json:"prev"`
	Hash   string `json:"hash"`
}

func auditHash(e AuditEntry) string {
	h := sha256.Sum256([]byte(e.TS + "\n" + e.Event + "\n" + e.Detail + "\n" + e.Prev))
	return hex.EncodeToString(h[:])
}

// Audit appends an entry to the hash-chained audit log.
func (r *Repo) Audit(event, detail string) {
	if len(detail) > 500 {
		detail = detail[:500]
	}
	p := filepath.Join(r.Dir, "audit.jsonl")
	es, _ := readLines[AuditEntry](p)
	prev := ""
	if len(es) > 0 {
		prev = es[len(es)-1].Hash
	}
	e := AuditEntry{TS: time.Now().UTC().Format(time.RFC3339), Event: event, Detail: detail, Prev: prev}
	e.Hash = auditHash(e)
	_ = appendLine(p, e)
}

// AuditEntries returns the log.
func (r *Repo) AuditEntries() ([]AuditEntry, error) {
	return readLines[AuditEntry](filepath.Join(r.Dir, "audit.jsonl"))
}

// VerifyAudit checks the hash chain.
func (r *Repo) VerifyAudit() error {
	es, err := r.AuditEntries()
	if err != nil {
		return err
	}
	prev := ""
	for i, e := range es {
		if e.Prev != prev || e.Hash != auditHash(e) {
			return fmt.Errorf("audit log chain broken at entry %d", i+1)
		}
		prev = e.Hash
	}
	return nil
}

// ---- cursors, inbox, quarantine, sent, presence ----

// Cursor tracks the last verified envelope per sender.
type Cursor struct {
	Seq         uint64 `json:"seq"`
	LastID      string `json:"lastId"`
	PresenceSeq uint64 `json:"presenceSeq"`
}

// Cursors loads all sender cursors.
func (r *Repo) Cursors() map[string]Cursor {
	m := map[string]Cursor{}
	_ = readJSON(filepath.Join(r.Dir, "cursors.json"), &m)
	return m
}

// SaveCursors persists cursors.
func (r *Repo) SaveCursors(m map[string]Cursor) error {
	return writeJSON(filepath.Join(r.Dir, "cursors.json"), m)
}

// Record is a delivered message.
type Record struct {
	ID       string           `json:"id"`
	From     string           `json:"from"`
	FromName string           `json:"fromName"`
	TS       string           `json:"ts"`   // the sender's claimed time (informational only)
	Seen     string           `json:"seen"` // when WE received it; thread ordering uses our own clock
	Trust    int              `json:"trust"`
	Warnings []string         `json:"warnings,omitempty"`
	Msg      *message.Message `json:"msg"`
}

// Held is a quarantined message: never shown to an agent.
type Held struct {
	ID       string           `json:"id"`
	From     string           `json:"from"`
	FromName string           `json:"fromName"`
	TS       string           `json:"ts"`
	Reasons  []string         `json:"reasons"`
	Msg      *message.Message `json:"msg"`
}

// AppendInbox stores a delivered message.
func (r *Repo) AppendInbox(rec Record) error {
	return appendDurable(filepath.Join(r.Dir, "inbox.jsonl"), rec)
}

// Inbox returns delivered messages (peers').
func (r *Repo) Inbox() ([]Record, error) {
	return readLines[Record](filepath.Join(r.Dir, "inbox.jsonl"))
}

// AppendHeld stores a quarantined message.
func (r *Repo) AppendHeld(h Held) error {
	return appendDurable(filepath.Join(r.Dir, "quarantine.jsonl"), h)
}

// Held returns quarantined messages.
func (r *Repo) Held() ([]Held, error) {
	return readLines[Held](filepath.Join(r.Dir, "quarantine.jsonl"))
}

// HasMessage reports whether a peer's message was already stored, in the inbox or in quarantine.
func (r *Repo) HasMessage(id string) (bool, error) {
	in, err := r.Inbox()
	if err != nil {
		return false, err
	}
	for _, m := range in {
		if m.ID == id {
			return true, nil
		}
	}
	held, err := r.Held()
	if err != nil {
		return false, err
	}
	for _, h := range held {
		if h.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// Sent is a message this device sent.
type Sent struct {
	ID  string           `json:"id"`
	TS  string           `json:"ts"`
	Msg *message.Message `json:"msg"`
}

// AppendSent stores an outgoing message locally (our own thread history).
func (r *Repo) AppendSent(s Sent) error { return appendLine(filepath.Join(r.Dir, "sent.jsonl"), s) }

// SentAll returns what this device has sent.
func (r *Repo) SentAll() ([]Sent, error) { return readLines[Sent](filepath.Join(r.Dir, "sent.jsonl")) }

// Own is this device's outgoing chain state.
type Own struct {
	Seq         uint64 `json:"seq"`
	LastID      string `json:"lastId"`
	PresenceSeq uint64 `json:"presenceSeq"`
}

// Own loads the outgoing chain state.
func (r *Repo) Own() Own {
	var o Own
	_ = readJSON(filepath.Join(r.Dir, "own.json"), &o)
	return o
}

// SaveOwn persists the outgoing chain state.
func (r *Repo) SaveOwn(o Own) error { return writeJSON(filepath.Join(r.Dir, "own.json"), o) }

// PresenceRec is the latest beacon from a peer.
type PresenceRec struct {
	From     string           `json:"from"`
	FromName string           `json:"fromName"`
	TS       string           `json:"ts"`
	Msg      *message.Message `json:"msg"`
}

// SavePresence stores a peer's latest beacon.
func (r *Repo) SavePresence(p PresenceRec) error {
	return writeJSON(filepath.Join(r.Dir, "presence", p.From+".json"), p)
}

// Presence returns all known peer beacons.
func (r *Repo) Presence() []PresenceRec {
	ents, _ := os.ReadDir(filepath.Join(r.Dir, "presence"))
	var out []PresenceRec
	for _, e := range ents {
		var p PresenceRec
		if readJSON(filepath.Join(r.Dir, "presence", e.Name()), &p) == nil && p.Msg != nil {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].From < out[j].From })
	return out
}

// ---- rate counters ----

// RateAdd records an accepted inbound event for a key and returns the count in the last 24h.
func (r *Repo) RateAdd(key string, now time.Time) int {
	p := filepath.Join(r.Dir, "rate.json")
	m := map[string][]int64{}
	_ = readJSON(p, &m)
	cut := now.Add(-24 * time.Hour).Unix()
	var keep []int64
	for _, t := range m[key] {
		if t >= cut {
			keep = append(keep, t)
		}
	}
	keep = append(keep, now.Unix())
	m[key] = keep
	_ = writeJSON(p, m)
	return len(keep)
}

// RateUndo takes back the latest event for a key: the message it counted will be tried again.
func (r *Repo) RateUndo(key string) {
	p := filepath.Join(r.Dir, "rate.json")
	m := map[string][]int64{}
	_ = readJSON(p, &m)
	if n := len(m[key]); n > 0 {
		m[key] = m[key][:n-1]
		_ = writeJSON(p, m)
	}
}

// RateCount returns the number of events for key in the last 24h without recording one.
func (r *Repo) RateCount(key string, now time.Time) int {
	m := map[string][]int64{}
	_ = readJSON(filepath.Join(r.Dir, "rate.json"), &m)
	n := 0
	for _, t := range m[key] {
		if t >= now.Add(-24*time.Hour).Unix() {
			n++
		}
	}
	return n
}

// ---- generic per-repo JSON blobs (mandate, beacon state, brief cursor, design items) ----

// Load reads name.json into v (missing file leaves v untouched).
func (r *Repo) Load(name string, v any) error { return readJSON(filepath.Join(r.Dir, name+".json"), v) }

// Save writes v to name.json.
func (r *Repo) Save(name string, v any) error {
	return writeJSON(filepath.Join(r.Dir, name+".json"), v)
}

// Lock takes a simple advisory lock (O_EXCL lock file, stale after 60s). Returns an unlock func.
func (r *Repo) Lock() (func(), error) {
	p := filepath.Join(r.Dir, "lock")
	deadline := time.Now().Add(20 * time.Second)
	for {
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(fmt.Sprint(os.Getpid()))
			f.Close()
			return func() { _ = os.Remove(p) }, nil
		}
		if st, e := os.Stat(p); e == nil && time.Since(st.ModTime()) > 5*time.Minute {
			_ = os.Remove(p)
			continue
		}
		if time.Now().After(deadline) {
			return nil, errors.New("another diplomat process holds the repo lock")
		}
		time.Sleep(100 * time.Millisecond)
	}
}
