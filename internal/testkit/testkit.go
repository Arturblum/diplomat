// Package testkit builds a throwaway "world" for tests and the demo: a bare repository standing in
// for GitLab, and two developers, each with their own clone, DIPLOMAT_HOME and identity.
// All state lives under a temp directory outside the working tree. No secret literals live here.
package testkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/envelope"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/inbound"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/outbound"
	"github.com/Arturblum/agent-diplomat/internal/pouch"
	"github.com/Arturblum/agent-diplomat/internal/store"
	"github.com/Arturblum/agent-diplomat/internal/syncer"
)

// Dev is one developer's machine.
type Dev struct {
	Name   string
	Dir    string // clone
	Home   *store.Home
	ID     *identity.Device
	RepoID string
	Repo   *store.Repo
	Git    *pouch.Git
	Sender *outbound.Sender
}

// World is two developers and a shared remote.
type World struct {
	Root   string
	Remote string
	A, B   *Dev
}

// Git runs git in dir with a hermetic environment and fails the test on error.
func Git(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// Write creates a file (with parents) inside a clone.
func Write(t testing.TB, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// New creates the world. Files given in seed are committed to the initial commit.
func New(t testing.TB, seed map[string]string) *World {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.invalid")
	root := t.TempDir()
	w := &World{Root: root, Remote: filepath.Join(root, "remote.git")}
	Git(t, root, "init", "--bare", "-b", "main", w.Remote)
	seedDir := filepath.Join(root, "seed")
	Git(t, root, "init", "-b", "main", seedDir)
	Write(t, seedDir, "README.md", "# demo\n")
	for p, c := range seed {
		Write(t, seedDir, p, c)
	}
	Git(t, seedDir, "add", "-A")
	Git(t, seedDir, "commit", "-m", "initial")
	Git(t, seedDir, "remote", "add", "origin", w.Remote)
	Git(t, seedDir, "push", "origin", "main")
	w.A = w.dev(t, "arthur")
	w.B = w.dev(t, "dana")
	return w
}

func (w *World) dev(t testing.TB, name string) *Dev {
	t.Helper()
	dir := filepath.Join(w.Root, name)
	Git(t, w.Root, "clone", w.Remote, dir)
	home, err := store.Open(filepath.Join(w.Root, name+"-home"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := identity.Generate(name)
	if err != nil {
		t.Fatal(err)
	}
	if err := id.Save(home.Dir); err != nil {
		t.Fatal(err)
	}
	hooks, _ := pouch.EnsureNoHooksDir(home.Dir)
	g := pouch.New(dir, "origin", "", hooks)
	rid, err := g.RepoID()
	if err != nil {
		t.Fatal(err)
	}
	repo, err := home.Repo(rid)
	if err != nil {
		t.Fatal(err)
	}
	d := &Dev{Name: name, Dir: dir, Home: home, ID: id, RepoID: rid, Repo: repo, Git: g}
	d.Sender = &outbound.Sender{Dev: id, Home: home, Repo: repo, RepoID: rid, Git: g}
	return d
}

// Pair makes both developers trust each other at the given level (pairing is mutual here).
func (w *World) Pair(t testing.TB, level int) {
	t.Helper()
	for _, p := range [][2]*Dev{{w.A, w.B}, {w.B, w.A}} {
		if err := p[0].Home.AddPeer(p[1].ID.Card, p[0].RepoID); err != nil {
			t.Fatal(err)
		}
		if err := p[0].Home.SetTrust(p[1].ID.Card.DeviceID, p[0].RepoID, level); err != nil {
			t.Fatal(err)
		}
	}
}

// Sync runs one sync for the developer.
func (d *Dev) Sync(t testing.TB) *syncer.Report {
	t.Helper()
	rep, err := syncer.Sync(d.ID, d.Home, d.Repo, d.RepoID, d.Git, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.FetchError != nil {
		t.Fatalf("fetch: %v", rep.FetchError)
	}
	return rep
}

// Pipe returns an inbound pipeline for direct injection of crafted envelopes.
func (d *Dev) Pipe() *inbound.Pipeline {
	return &inbound.Pipeline{Dev: d.ID, Home: d.Home, Repo: d.Repo, RepoID: d.RepoID}
}

// Craft seals an arbitrary inner JSON payload from sender to the recipients, bypassing every
// outbound check. It is how the red-team suite plays a fully malicious (but validly paired) peer.
func Craft(t testing.TB, sender *identity.Device, recips []identity.Card, repoID, kind string, seq uint64, prev string, inner []byte) (raw []byte, id string) {
	t.Helper()
	env, err := envelope.Seal(sender, recips, envelope.Header{Seq: seq, Prev: prev, TS: "2026-01-01T00:00:00Z", Repo: repoID, Kind: kind}, inner)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = envelope.Encode(env)
	if err != nil {
		t.Fatal(err)
	}
	return raw, env.ID
}

// Msg returns a minimal message of the given type addressed to nobody in particular (Send fills recipients).
func Msg(typ string) *message.Message { return &message.Message{Type: typ} }
