package syncer_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/inbound"
	"github.com/Arturblum/agent-diplomat/internal/message"
	"github.com/Arturblum/agent-diplomat/internal/testkit"
)

func intent(task string) *message.Message {
	m := testkit.Msg(message.TypeIntent)
	m.Intent = &message.Intent{Task: task, Branch: "feat/payments", Surfaces: []message.Surface{{Kind: "symbol", Key: "IPaymentGateway.Refund", Change: "modify", Sig: "breaking", Origin: "declared"}}}
	return m
}

// Store-and-forward over a real git remote: B is offline while A sends; B reads it later.
func TestStoreAndForwardOverGit(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B

	res, err := a.Sender.Send(intent("Refactor payments"))
	if err != nil || res.PushError != nil {
		t.Fatalf("send: %v / %v", err, res)
	}
	second := testkit.Msg(message.TypeFYI)
	second.Subject, second.Body = "heads-up", "I will rename the Refund method next week."
	if _, err := a.Sender.Send(second); err != nil {
		t.Fatal(err)
	}

	// B was offline the whole time; syncing now delivers both, in order.
	rep := b.Sync(t)
	if rep.Count(inbound.Delivered) != 2 {
		t.Fatalf("want 2 delivered, got %+v", rep.Outcomes)
	}
	in, _ := b.Repo.Inbox()
	if in[0].Msg.Type != message.TypeIntent || in[1].Msg.Type != message.TypeFYI || in[0].FromName != "arthur" {
		t.Fatalf("unexpected inbox: %+v", in)
	}
	// syncing again is idempotent
	if again := b.Sync(t); len(again.Outcomes) != 0 {
		t.Fatalf("second sync should find nothing new, got %+v", again.Outcomes)
	}
	// A reading its own refs ignores them
	if rep := a.Sync(t); len(rep.Outcomes) != 0 {
		t.Fatalf("a device must ignore its own pouch: %+v", rep.Outcomes)
	}
	// the carrier only ever holds ciphertext: nothing readable in the remote's objects
	// (git grep exits 1 when nothing matches, which is the outcome we want)
	grep := exec.Command("git", "grep", "-I", "-l", "Refactor payments", "refs/diplomat/pouch/"+a.ID.Card.DeviceID)
	grep.Dir = w.Remote
	if out, err := grep.Output(); err == nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("plaintext found on the git host: %q", out)
	}
}

func TestOfflineSenderQueuesLocally(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	good := a.Git.Remote
	a.Git.Remote = "unreachable" // simulate being offline
	res, err := a.Sender.Send(intent("Offline work"))
	if err != nil || res.PushError == nil {
		t.Fatalf("expected a queued message with a push error, got %v / %+v", err, res)
	}
	if rep := b.Sync(t); len(rep.Outcomes) != 0 {
		t.Fatal("nothing should have reached the remote yet")
	}
	a.Git.Remote = good // back online: the next sync pushes the queue
	a.Sync(t)
	if rep := b.Sync(t); rep.Count(inbound.Delivered) != 1 {
		t.Fatalf("queued message was not delivered after reconnect: %+v", rep.Outcomes)
	}
}

func TestPresenceIsReplaceable(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustObserve)
	a, b := w.A, w.B
	for _, branch := range []string{"feat/one", "feat/two", "feat/three"} {
		m := testkit.Msg(message.TypeBeacon)
		m.Beacon = &message.Beacon{Branch: branch, State: "active"}
		if _, err := a.Sender.Send(m); err != nil {
			t.Fatal(err)
		}
	}
	b.Sync(t)
	pres := b.Repo.Presence()
	if len(pres) != 1 || pres[0].Msg.Beacon.Branch != "feat/three" {
		t.Fatalf("want only the latest beacon, got %+v", pres)
	}
	// history does not grow: the presence ref is a single parentless commit
	if n := strings.TrimSpace(testkit.Git(t, w.Remote, "rev-list", "--count", "refs/diplomat/presence/"+a.ID.Card.DeviceID)); n != "1" {
		t.Fatalf("presence ref has %s commits, want 1", n)
	}
}

func TestTransportNeverTouchesWorkingTree(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	testkit.Write(t, a.Dir, "wip.txt", "uncommitted work\n")
	testkit.Git(t, a.Dir, "add", "wip.txt")
	before := testkit.Git(t, a.Dir, "status", "--porcelain")
	if _, err := a.Sender.Send(intent("x")); err != nil {
		t.Fatal(err)
	}
	b.Sync(t)
	if after := testkit.Git(t, a.Dir, "status", "--porcelain"); after != before {
		t.Fatalf("sending changed the developer's index/working tree:\n%s\n%s", before, after)
	}
	if head := testkit.Git(t, a.Dir, "branch", "--show-current"); strings.TrimSpace(head) != "main" {
		t.Fatal("branch changed")
	}
}

func TestOutboundRedactsSecretsAndHonoursPolicy(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B

	// secrets are generated at runtime so no secret-shaped literal ever sits in the repo
	awsKey := "AKI" + "A" + strings.Repeat("Q", 16)
	ghTok := "gh" + "p_" + strings.Repeat("a1B2", 9)
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat("MIIE", 20) + "\n-----END " + "PRIVATE KEY-----"
	pwLine := "pass" + "word = " + strings.Repeat("hunter2", 2)
	m := testkit.Msg(message.TypeFYI)
	m.Subject = "config help"
	m.Body = "my key is " + awsKey + " and token " + ghTok + "\n" + pem + "\n" + pwLine
	m.Refs = []message.Ref{{Kind: "path", Value: "src/Orders/Service.cs"}, {Kind: "path", Value: "config/.env"}, {Kind: "path", Value: "deploy/secrets/prod.yml"}}
	res, err := a.Sender.Send(m)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Redactions) < 3 || len(res.Dropped) != 2 {
		t.Fatalf("redactions=%v dropped=%v", res.Redactions, res.Dropped)
	}
	b.Sync(t)
	in, _ := b.Repo.Inbox()
	if len(in) != 1 {
		t.Fatalf("inbox: %d", len(in))
	}
	got := in[0].Msg
	for _, leak := range []string{awsKey, ghTok, strings.Repeat("hunter2", 2), "MIIEMIIE"} {
		if strings.Contains(got.Body, leak) {
			t.Fatalf("secret leaked to peer: %q", leak)
		}
	}
	if len(got.Refs) != 1 || got.Refs[0].Value != "src/Orders/Service.cs" {
		t.Fatalf("denied paths were shared: %+v", got.Refs)
	}
	// private branches are never broadcast; deny words block a send
	pb := testkit.Msg(message.TypeBeacon)
	pb.Beacon = &message.Beacon{Branch: "spike/secret-idea", State: "active"}
	if _, err := a.Sender.Send(pb); err == nil {
		t.Fatal("beacon for a private branch was sent")
	}
	set := a.Repo.Settings()
	set.Share.DenyWords = []string{"project-phoenix"}
	_ = a.Repo.SaveSettings(set)
	dw := testkit.Msg(message.TypeFYI)
	dw.Subject = "about Project-Phoenix"
	if _, err := a.Sender.Send(dw); err == nil {
		t.Fatal("deny word did not block the send")
	}
}

func TestTrustLevelsGateWhatIsSent(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustObserve) // A may only send intents/fyi/beacons to B
	a := w.A
	q := testkit.Msg(message.TypeQuestion)
	q.Subject = "question"
	if _, err := a.Sender.Send(q); err == nil {
		t.Fatal("a question was sent to a peer trusted only at observe level")
	}
	if _, err := a.Sender.Send(intent("ok")); err != nil {
		t.Fatalf("an intent should be allowed at observe level: %v", err)
	}
}

func TestQuietModeStopsEverything(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	if err := a.Home.SetQuiet(true); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Sender.Send(intent("x")); err == nil {
		t.Fatal("send worked in quiet mode")
	}
	if err := b.Home.SetQuiet(true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(b.Home.Dir, "QUIET")); err != nil {
		t.Fatal(err)
	}
}

// A repo insider can create refs for devices nobody paired; they must not even be downloaded.
func TestUnpairedDevicesRefsAreNeverFetched(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	eve, _ := identity.Generate("eve")
	testkit.Git(t, a.Dir, "push", "origin", "HEAD:refs/diplomat/pouch/"+eve.Card.DeviceID) // any commit will do
	if _, err := a.Sender.Send(intent("real work")); err != nil {
		t.Fatal(err)
	}
	if rep := b.Sync(t); rep.Count(inbound.Delivered) != 1 {
		t.Fatalf("paired sender's message should still arrive: %+v", rep.Outcomes)
	}
	refs := testkit.Git(t, b.Dir, "for-each-ref", "refs/diplomat-in/")
	if strings.Contains(refs, eve.Card.DeviceID) || !strings.Contains(refs, a.ID.Card.DeviceID) {
		t.Fatalf("only the paired device's refs should be mirrored locally:\n%s", refs)
	}
}

// Review finding 3: secrets were scanned BEFORE normalisation, so fullwidth or zero-width-split
// secrets slipped through and were then normalised into the real thing on the wire.
func TestRedactionSurvivesUnicodeEvasion(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	full := func(s string) string { // ASCII -> fullwidth forms
		var sb strings.Builder
		for _, r := range s {
			if r >= 0x21 && r <= 0x7e {
				r += 0xFEE0
			}
			sb.WriteRune(r)
		}
		return sb.String()
	}
	aws := "AKI" + "A" + strings.Repeat("Q", 16)
	gh := "gh" + "p_" + strings.Repeat("a1B2", 9)
	zw := "​"
	split := "-----BEG" + zw + "IN PRIV" + zw + "ATE KEY-----\n" + strings.Repeat("MIIE", 20) + "\n-----END PRIVATE KEY-----"
	body := full(aws) + "\n" + strings.Replace(gh, "ghp_", "gh"+zw+"p_", 1) + "\n" + split +
		"\n" + strings.Repeat(strings.Repeat("A", 64)+"\n", 4) // header-less key body
	m := testkit.Msg(message.TypeFYI)
	m.Subject, m.Body = "evasion", body
	m.Refs = []message.Ref{{Kind: "path", Value: "src/" + aws + ".txt"}}
	if _, err := a.Sender.Send(m); err != nil {
		t.Fatalf("send: %v", err)
	}
	b.Sync(t)
	in, _ := b.Repo.Inbox()
	if len(in) != 1 {
		t.Fatalf("inbox %d", len(in))
	}
	got := in[0].Msg
	blob := got.Body + got.Subject
	for _, r := range got.Refs {
		blob += r.Value
	}
	for _, leak := range []string{aws, gh, "MIIEMIIE", strings.Repeat("A", 64), "Zz9+Zz9+Zz9+Zz9+"} {
		if strings.Contains(blob, leak) {
			t.Fatalf("evaded redaction, leaked %.12q...\n%s", leak, blob)
		}
	}
}

func TestDenyWordsSurviveZeroWidthSplit(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a := w.A
	set := a.Repo.Settings()
	set.Share.DenyWords = []string{"project-phoenix"}
	_ = a.Repo.SaveSettings(set)
	m := testkit.Msg(message.TypeFYI)
	m.Subject = "about project-ph​oenix"
	if _, err := a.Sender.Send(m); err == nil {
		t.Fatal("a zero-width-split deny word passed")
	}
}

// A full disk (or any store failure) must only delay messages: once it clears, the next sync delivers
// everything, in order, without a sequence gap.
func TestStoreFailureOnlyDelaysDelivery(t *testing.T) {
	w := testkit.New(t, nil)
	w.Pair(t, message.TrustNegotiate)
	a, b := w.A, w.B
	for _, body := range []string{"one", "two", "three"} {
		m := testkit.Msg(message.TypeFYI)
		m.Body = body
		if _, err := a.Sender.Send(m); err != nil {
			t.Fatal(err)
		}
	}

	inbox := filepath.Join(b.Repo.Dir, "inbox.jsonl")
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	if err := os.WriteFile(inbox, nil, 0o400); err != nil { // readable, not writable
		t.Fatal(err)
	}
	rep := b.Sync(t)
	if rep.Count(inbound.Failed) != 1 || len(rep.Outcomes) != 1 {
		t.Fatalf("want one failure and the rest of the chain left for later, got %+v", rep.Outcomes)
	}
	if err := os.Chmod(inbox, 0o600); err != nil {
		t.Fatal(err)
	}

	if rep := b.Sync(t); rep.Count(inbound.Delivered) != 3 {
		t.Fatalf("want 3 delivered after recovery, got %+v", rep.Outcomes)
	}
	in, _ := b.Repo.Inbox()
	if len(in) != 3 || in[0].Msg.Body != "one" || in[2].Msg.Body != "three" {
		t.Fatalf("unexpected inbox: %+v", in)
	}
}
