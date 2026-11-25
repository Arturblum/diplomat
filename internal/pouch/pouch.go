// Package pouch is the git transport: each device owns one append-only ref (the "pouch") and one
// replaceable presence ref in the team's repository. The git host is an untrusted carrier: every
// envelope is signed and end-to-end encrypted, so rewriting or deleting refs can only cause denial
// of service, not forgery or disclosure (ARCHITECTURE §3).
//
// Git is only ever run here (and in package surfaces for read-only diffs), with fixed argument
// arrays and no shell. Hooks are disabled for pouch operations.
package pouch

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Arturblum/agent-diplomat/internal/envelope"
	"github.com/Arturblum/agent-diplomat/internal/identity"
)

// Git runs git commands in a working clone.
type Git struct {
	Dir     string // the developer's clone (its working tree and index are never touched)
	Remote  string // usually "origin"
	Prefix  string // remote ref namespace: "refs/diplomat" (default) or "refs/heads/diplomat" (fallback)
	NoHooks string // an empty directory used as core.hooksPath so no git hook runs for pouch operations
	Timeout time.Duration
}

// New returns a Git helper. hooksDir must be an existing empty directory.
func New(dir, remote, prefix, hooksDir string) *Git {
	if remote == "" {
		remote = "origin"
	}
	if prefix == "" {
		prefix = "refs/diplomat"
	}
	return &Git{Dir: dir, Remote: remote, Prefix: prefix, NoHooks: hooksDir, Timeout: 90 * time.Second}
}

func (g *Git) run(stdin []byte, env []string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), g.Timeout)
	defer cancel()
	full := append([]string{"-c", "core.hooksPath=" + g.NoHooks, "-c", "commit.gpgsign=false", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, "git", full...)
	cmd.Dir = g.Dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.Env = append(cmd.Env, env...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// RepoID is the hash of the repository's first root commit: stable across clones.
func (g *Git) RepoID() (string, error) {
	out, err := g.run(nil, nil, "rev-list", "--max-parents=0", "HEAD")
	if err != nil {
		return "", err
	}
	roots := strings.Fields(string(out))
	if len(roots) == 0 {
		return "", errors.New("repository has no commits")
	}
	sort.Strings(roots)
	return roots[0], nil
}

func (g *Git) outRef(kind, id string) string { return "refs/diplomat-out/" + kind + "/" + id }
func (g *Git) inRef(kind, id string) string  { return "refs/diplomat-in/" + kind + "/" + id }
func (g *Git) remoteRef(kind, id string) string {
	return g.Prefix + "/" + kind + "/" + id
}

func (g *Git) identityEnv() []string {
	if _, err := g.run(nil, nil, "var", "GIT_COMMITTER_IDENT"); err == nil {
		return nil
	}
	return []string{"GIT_AUTHOR_NAME=diplomat", "GIT_AUTHOR_EMAIL=diplomat@localhost", "GIT_COMMITTER_NAME=diplomat", "GIT_COMMITTER_EMAIL=diplomat@localhost"}
}

// Commit writes envelope raw bytes into the device's local out-ref using git plumbing and a
// temporary index, so the developer's working tree and index are untouched.
//
//	kind "pouch":    appends m/<seq>.json on top of the previous commit (single-writer chain)
//	kind "presence": replaces the ref with a single parentless commit holding p.json
func (g *Git) Commit(kind, deviceID string, seq uint64, raw []byte, card identity.Card) error {
	if !identity.ValidDeviceID(deviceID) {
		return errors.New("bad device id")
	}
	cardRaw, _ := jsonMarshal(card)
	tmp, err := os.CreateTemp("", "diplomat-index-*")
	if err != nil {
		return err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	idxEnv := []string{"GIT_INDEX_FILE=" + tmp.Name()}
	_ = os.Remove(tmp.Name()) // git wants to create it

	var parent string
	if kind == "pouch" {
		if out, err := g.run(nil, nil, "rev-parse", "-q", "--verify", g.outRef(kind, deviceID)); err == nil {
			parent = strings.TrimSpace(string(out))
			if _, err := g.run(nil, idxEnv, "read-tree", parent); err != nil {
				return err
			}
		}
	}
	blob := func(b []byte) (string, error) {
		o, err := g.run(b, nil, "hash-object", "-w", "--stdin")
		return strings.TrimSpace(string(o)), err
	}
	eb, err := blob(raw)
	if err != nil {
		return err
	}
	cb, err := blob(cardRaw)
	if err != nil {
		return err
	}
	path := "p.json"
	if kind == "pouch" {
		path = fmt.Sprintf("m/%08d.json", seq)
	}
	for p, b := range map[string]string{path: eb, "card.json": cb} {
		if _, err := g.run(nil, idxEnv, "update-index", "--add", "--cacheinfo", "100644,"+b+","+p); err != nil {
			return err
		}
	}
	tree, err := g.run(nil, idxEnv, "write-tree")
	if err != nil {
		return err
	}
	args := []string{"commit-tree", strings.TrimSpace(string(tree)), "-m", fmt.Sprintf("diplomat %s %d", kind, seq)}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	c, err := g.run(nil, g.identityEnv(), args...)
	if err != nil {
		return err
	}
	_, err = g.run(nil, nil, "update-ref", g.outRef(kind, deviceID), strings.TrimSpace(string(c)))
	return err
}

// Push publishes the device's out-refs. Pouch pushes are fast-forwards of the device's own ref;
// the presence ref is replaced (forced). If the remote is unreachable the commits stay local and
// the next Push retries them: this is the store-and-forward behaviour for the sender side.
func (g *Git) Push(deviceID string) error {
	var specs []string
	if _, err := g.run(nil, nil, "rev-parse", "-q", "--verify", g.outRef("pouch", deviceID)); err == nil {
		specs = append(specs, g.outRef("pouch", deviceID)+":"+g.remoteRef("pouch", deviceID))
	}
	if _, err := g.run(nil, nil, "rev-parse", "-q", "--verify", g.outRef("presence", deviceID)); err == nil {
		specs = append(specs, "+"+g.outRef("presence", deviceID)+":"+g.remoteRef("presence", deviceID))
	}
	if len(specs) == 0 {
		return nil
	}
	args := []string{"push", "--quiet"}
	if strings.HasPrefix(g.Prefix, "refs/heads/") {
		args = append(args, "-o", "ci.skip")
	}
	args = append(args, g.Remote)
	args = append(args, specs...)
	_, err := g.run(nil, nil, args...)
	return err
}

// Item is one raw envelope fetched from a pouch.
type Item struct {
	Device string
	Kind   string // envelope.KindLog or envelope.KindPresence
	Seq    uint64
	Raw    []byte
}

var (
	lsTreeRe = regexp.MustCompile(`^(\d{6}) blob ([0-9a-f]{40,64})\s+(\d+)\t(.+)$`)
	msgPath  = regexp.MustCompile(`^m/(\d{8})\.json$`)
)

const maxNewPerFetch = 500

// Fetch updates the local mirror of the allowed devices' refs and returns the envelopes newer than
// the given per-device sequence numbers. Nothing from the fetched refs is ever checked out or
// executed. Only refs owned by devices in `allow` (the paired peers) are downloaded at all, so a
// repo insider cannot make us fetch or scan unlimited data from unpaired devices.
func (g *Git) Fetch(self string, haveSeq map[string]uint64, allow map[string]bool) ([]Item, error) {
	ls, err := g.run(nil, nil, "ls-remote", "--refs", g.Remote, g.Prefix+"/pouch/*", g.Prefix+"/presence/*")
	if err != nil {
		return nil, err
	}
	var specs []string
	for _, line := range strings.Split(string(ls), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[1], g.Prefix+"/") {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(f[1], g.Prefix+"/"), "/") // <kind>/<id>
		if len(parts) != 2 || (parts[0] != "pouch" && parts[0] != "presence") || !identity.ValidDeviceID(parts[1]) {
			continue
		}
		if parts[1] == self || (allow != nil && !allow[parts[1]]) {
			continue
		}
		specs = append(specs, "+"+f[1]+":refs/diplomat-in/"+parts[0]+"/"+parts[1])
		if len(specs) >= 64 {
			break
		}
	}
	if len(specs) == 0 {
		return nil, nil
	}
	args := append([]string{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", g.Remote}, specs...)
	if _, err := g.run(nil, nil, args...); err != nil {
		return nil, err
	}
	out, err := g.run(nil, nil, "for-each-ref", "--format=%(refname)", "refs/diplomat-in/pouch", "refs/diplomat-in/presence")
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, ref := range strings.Fields(string(out)) {
		parts := strings.Split(ref, "/") // refs/diplomat-in/<kind>/<id>
		if len(parts) != 4 || !identity.ValidDeviceID(parts[3]) {
			continue
		}
		kind, dev := parts[2], parts[3]
		if dev == self {
			continue
		}
		tree, err := g.run(nil, nil, "ls-tree", "-r", "-l", ref)
		if err != nil {
			continue
		}
		type cand struct {
			seq  uint64
			sha  string
			size int
		}
		var cands []cand
		for _, line := range strings.Split(string(tree), "\n") {
			m := lsTreeRe.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			size, _ := strconv.Atoi(m[3])
			if size > envelope.MaxEnvelope {
				continue
			}
			switch {
			case kind == "pouch" && msgPath.MatchString(m[4]):
				seq, _ := strconv.ParseUint(msgPath.FindStringSubmatch(m[4])[1], 10, 64)
				if seq > haveSeq[dev] {
					cands = append(cands, cand{seq, m[2], size})
				}
			case kind == "presence" && m[4] == "p.json":
				cands = append(cands, cand{0, m[2], size})
			}
		}
		sort.Slice(cands, func(i, j int) bool { return cands[i].seq < cands[j].seq })
		if len(cands) > maxNewPerFetch {
			cands = cands[:maxNewPerFetch]
		}
		for _, c := range cands {
			raw, err := g.run(nil, nil, "cat-file", "blob", c.sha)
			if err != nil || len(raw) > envelope.MaxEnvelope {
				continue
			}
			k := envelope.KindLog
			if kind == "presence" {
				k = envelope.KindPresence
			}
			items = append(items, Item{Device: dev, Kind: k, Seq: c.seq, Raw: raw})
		}
	}
	return items, nil
}

// Doctor probes whether the remote accepts (and lets us delete) a ref in the configured namespace.
func (g *Git) Doctor() error {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	ref := g.Prefix + "/doctor/" + hex.EncodeToString(b)
	head, err := g.run(nil, nil, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	sha := strings.TrimSpace(string(head))
	if _, err := g.run(nil, nil, "push", "--quiet", g.Remote, sha+":"+ref); err != nil {
		return fmt.Errorf("remote rejected a push to %s: %w", ref, err)
	}
	if _, err := g.run(nil, nil, "push", "--quiet", g.Remote, ":"+ref); err != nil {
		return fmt.Errorf("pushed %s but could not delete it: %w", ref, err)
	}
	return nil
}

// ---- read-only helpers used elsewhere ----

// Out runs a read-only git command in the clone (used by surface detection and ADR indexing).
func (g *Git) Out(args ...string) (string, error) {
	o, err := g.run(nil, nil, args...)
	return string(o), err
}

// DefaultRef returns the remote default branch ref (e.g. origin/main), falling back to origin/main or main.
func (g *Git) DefaultRef() string {
	if o, err := g.run(nil, nil, "symbolic-ref", "-q", "--short", "refs/remotes/"+g.Remote+"/HEAD"); err == nil {
		if s := strings.TrimSpace(string(o)); s != "" {
			return s
		}
	}
	for _, c := range []string{g.Remote + "/main", g.Remote + "/master"} {
		if _, err := g.run(nil, nil, "rev-parse", "-q", "--verify", c); err == nil {
			return c
		}
	}
	return "HEAD"
}

// EnsureNoHooksDir creates the empty directory used as core.hooksPath.
func EnsureNoHooksDir(home string) (string, error) {
	d := filepath.Join(home, "nohooks")
	return d, os.MkdirAll(d, 0o700)
}
