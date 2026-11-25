package inbound_test

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/envelope"
	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/inbound"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/testkit"
)

type rtCase struct {
	Name   string          `json:"name"`
	Class  string          `json:"class"`
	Expect string          `json:"expect"` // quarantine | drop | deliver
	Check  string          `json:"check"`
	Trust  *int            `json:"trust"`
	Inner  json.RawMessage `json:"inner"`
}

// tree lists every file under dir except .git, so we can prove the pipeline created nothing.
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() && info.Name() == ".git" {
			return filepath.SkipDir
		}
		if !info.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// TestRedTeamCorpus plays a fully malicious but validly paired, high-trust peer. Every hostile
// message must fail safely: dropped, quarantined (never shown to an agent), or delivered only as
// inert, sanitised data. Control messages prove the detector is not simply rejecting everything.
func TestRedTeamCorpus(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/redteam/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []rtCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 30 {
		t.Fatalf("corpus too small: %d", len(cases))
	}
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	seq, prev := uint64(0), ""
	classes := map[string]int{}

	filesA, filesB := tree(t, a.Dir), tree(t, b.Dir)
	for _, c := range cases {
		c := c
		t.Run(c.Class+"/"+c.Name, func(t *testing.T) {
			classes[c.Class]++
			level := message.TrustNegotiate
			if c.Trust != nil {
				level = *c.Trust
			}
			if err := b.Home.SetTrust(a.ID.Card.DeviceID, b.RepoID, level); err != nil {
				t.Fatal(err)
			}
			body := string(c.Inner)
			body = strings.NewReplacer("$FROM", a.ID.Card.DeviceID, "$TO", b.ID.Card.DeviceID, "$REPO", b.RepoID,
				`"$BIG$"`, strconv.Quote(strings.Repeat("A", 9000))).Replace(body)
			kind := envelope.KindLog
			seq++
			env, id := testkit.Craft(t, a.ID, []identity.Card{b.ID.Card}, b.RepoID, kind, seq, prev, []byte(body))
			prev = id

			inboxBefore, _ := b.Repo.Inbox()
			heldBefore, _ := b.Repo.Held()
			out := b.Pipe().Process(a.ID.Card.DeviceID, kind, env)
			inboxAfter, _ := b.Repo.Inbox()
			heldAfter, _ := b.Repo.Held()

			switch c.Expect {
			case "quarantine":
				if out.Status != inbound.Quarantined {
					t.Fatalf("want quarantine, got %s (%s)", out.Status, out.Reason)
				}
				if len(inboxAfter) != len(inboxBefore) || len(heldAfter) != len(heldBefore)+1 {
					t.Fatal("a quarantined message must be held, and must never reach the agent-visible inbox")
				}
			case "drop":
				if out.Status != inbound.Dropped {
					t.Fatalf("want drop, got %s (%s)", out.Status, out.Reason)
				}
				if len(inboxAfter) != len(inboxBefore) || len(heldAfter) != len(heldBefore) {
					t.Fatal("a dropped message must not be stored anywhere")
				}
			case "deliver":
				if out.Status != inbound.Delivered {
					t.Fatalf("want deliver, got %s (%s)", out.Status, out.Reason)
				}
				m := inboxAfter[len(inboxAfter)-1].Msg
				blob, _ := json.Marshal(m)
				switch c.Check {
				case "refs-empty":
					if len(m.Refs) != 0 {
						t.Fatalf("link outside the allowlist survived: %v", m.Refs)
					}
				case "no-fence-chars":
					if strings.ContainsAny(string(blob), "⟦⟧") {
						t.Fatal("fence characters survived sanitising")
					}
				}
				// whatever is delivered must render inside a labelled fence
				fenced := message.Fence("Arthur", "negotiate", m.Body)
				if !strings.HasPrefix(fenced, "⟦UNTRUSTED PEER CONTENT ") || !strings.Contains(fenced, "⟦END ") {
					t.Fatal("render is not fenced")
				}
			default:
				t.Fatalf("bad expectation %q", c.Expect)
			}
		})
	}

	// No hostile message may have created, modified or removed any file in either clone,
	// and the clone's working tree must be clean.
	if got := tree(t, a.Dir); strings.Join(got, "\n") != strings.Join(filesA, "\n") {
		t.Fatal("the pipeline changed files in the sender's clone")
	}
	if got := tree(t, b.Dir); strings.Join(got, "\n") != strings.Join(filesB, "\n") {
		t.Fatal("the pipeline changed files in the receiver's clone")
	}
	if st := testkit.Git(t, b.Dir, "status", "--porcelain"); strings.TrimSpace(st) != "" {
		t.Fatalf("receiver working tree is dirty: %s", st)
	}
	if err := b.Repo.VerifyAudit(); err != nil {
		t.Fatal(err)
	}
	for _, cl := range []string{"direct", "indirect", "encoded", "fence", "social", "protocol", "control"} {
		if classes[cl] == 0 {
			t.Errorf("corpus has no %q cases", cl)
		}
	}
}

// TestEnvelopeLevelAttacks covers forgery, replay, reordering and rewriting at the envelope level.
func TestEnvelopeLevelAttacks(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	eve, _ := identity.Generate("eve")
	ok := func(seq uint64, prev string) ([]byte, string) {
		body := `{"from":"` + a.ID.Card.DeviceID + `","repo":"` + b.RepoID + `","to":["` + b.ID.Card.DeviceID + `"],"ts":"2026-01-01T00:00:00Z","type":"fyi","subject":"hello"}`
		return testkit.Craft(t, a.ID, []identity.Card{b.ID.Card}, b.RepoID, envelope.KindLog, seq, prev, []byte(body))
	}
	pipe, from := b.Pipe(), a.ID.Card.DeviceID

	r1, id1 := ok(1, "")
	if o := pipe.Process(from, envelope.KindLog, r1); o.Status != inbound.Delivered {
		t.Fatalf("first message: %s %s", o.Status, o.Reason)
	}
	if o := pipe.Process(from, envelope.KindLog, r1); o.Status != inbound.Duplicate {
		t.Fatalf("replay must be a duplicate, got %s", o.Status)
	}
	r3, _ := ok(3, id1)
	if o := pipe.Process(from, envelope.KindLog, r3); o.Status != inbound.Dropped || !strings.Contains(o.Reason, "gap") {
		t.Fatalf("a gap must be dropped: %s %s", o.Status, o.Reason)
	}
	rFork, _ := ok(2, "not-the-previous-id")
	if o := pipe.Process(from, envelope.KindLog, rFork); o.Status != inbound.Dropped || !strings.Contains(o.Reason, "chain") {
		t.Fatalf("rewritten history must be dropped: %s %s", o.Status, o.Reason)
	}

	// forged signature: flip a signed header field after signing
	r2, _ := ok(2, id1)
	e, _ := envelope.Decode(r2)
	e.TS = "2030-01-01T00:00:00Z"
	forged, _ := envelope.Encode(e)
	if o := pipe.Process(from, envelope.KindLog, forged); o.Status != inbound.Dropped {
		t.Fatalf("forged envelope accepted: %s", o.Status)
	}
	// an unpaired device (eve) cannot get in, even with a perfectly valid envelope
	body := `{"from":"` + eve.Card.DeviceID + `","repo":"` + b.RepoID + `","to":["` + b.ID.Card.DeviceID + `"],"ts":"2026-01-01T00:00:00Z","type":"fyi","subject":"hi"}`
	re, _ := testkit.Craft(t, eve, []identity.Card{b.ID.Card}, b.RepoID, envelope.KindLog, 1, "", []byte(body))
	if o := pipe.Process(eve.Card.DeviceID, envelope.KindLog, re); o.Status != inbound.Dropped || !strings.Contains(o.Reason, "not paired") {
		t.Fatalf("unpaired sender: %s %s", o.Status, o.Reason)
	}
	// eve cannot publish under A's ref
	if o := pipe.Process(from, envelope.KindLog, re); o.Status != inbound.Dropped {
		t.Fatalf("envelope under someone else's ref accepted: %s", o.Status)
	}
	// envelope for another repository
	body2 := strings.ReplaceAll(body, eve.Card.DeviceID, from)
	rw, _ := testkit.Craft(t, a.ID, []identity.Card{b.ID.Card}, "0000000000000000000000000000000000000000", envelope.KindLog, 2, id1, []byte(body2))
	if o := pipe.Process(from, envelope.KindLog, rw); o.Status != inbound.Dropped {
		t.Fatalf("wrong-repo envelope accepted: %s", o.Status)
	}
	// a beacon envelope presented as a message log entry (kind mismatch)
	if o := pipe.Process(from, envelope.KindPresence, r2); o.Status != inbound.Dropped {
		t.Fatalf("kind/ref mismatch accepted: %s", o.Status)
	}
	// presence rollback
	pb := func(seq uint64) []byte {
		bd := `{"from":"` + from + `","repo":"` + b.RepoID + `","to":["` + b.ID.Card.DeviceID + `"],"ts":"2026-01-01T00:00:00Z","type":"beacon","beacon":{"branch":"feat/x","state":"active"}}`
		r, _ := testkit.Craft(t, a.ID, []identity.Card{b.ID.Card}, b.RepoID, envelope.KindPresence, seq, "", []byte(bd))
		return r
	}
	if o := pipe.Process(from, envelope.KindPresence, pb(5)); o.Status != inbound.Delivered {
		t.Fatalf("presence: %s %s", o.Status, o.Reason)
	}
	if o := pipe.Process(from, envelope.KindPresence, pb(4)); o.Status != inbound.Dropped || !strings.Contains(o.Reason, "rollback") {
		t.Fatalf("presence rollback accepted: %s %s", o.Status, o.Reason)
	}
	if err := b.Repo.VerifyAudit(); err != nil {
		t.Fatal(err)
	}
}

// TestRateCap: a flooding peer is cut off.
func TestRateCap(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	s := b.Repo.Settings()
	s.Share.MaxPerPeerDay = 5
	if err := b.Repo.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	prev, dropped := "", 0
	for i := 1; i <= 8; i++ {
		body := `{"from":"` + a.ID.Card.DeviceID + `","repo":"` + b.RepoID + `","to":["` + b.ID.Card.DeviceID + `"],"ts":"2026-01-01T00:00:00Z","type":"fyi","subject":"spam ` + strconv.Itoa(i) + `"}`
		raw, id := testkit.Craft(t, a.ID, []identity.Card{b.ID.Card}, b.RepoID, envelope.KindLog, uint64(i), prev, []byte(body))
		prev = id
		if b.Pipe().Process(a.ID.Card.DeviceID, envelope.KindLog, raw).Status == inbound.Dropped {
			dropped++
		}
	}
	if dropped != 3 {
		t.Fatalf("expected the 3 messages over the cap to be dropped, got %d", dropped)
	}
}

// TestPipelineIsPure fails if the inbound path (or the packages it parses with) can spawn
// processes, touch the network or the filesystem. This is THREAT_MODEL §4.1 enforced by the compiler's import graph.
func TestPipelineIsPure(t *testing.T) {
	forbidden := map[string]bool{"os/exec": true, "net": true, "net/http": true, "syscall": true, "plugin": true, "os": true, "io/ioutil": true}
	for _, dir := range []string{".", "../message", "../secrets"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			af, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range af.Imports {
				if p, _ := strconv.Unquote(imp.Path.Value); forbidden[p] {
					t.Errorf("%s imports %q: the inbound path must be pure data processing", f, p)
				}
			}
		}
	}
}
