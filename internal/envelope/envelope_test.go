package envelope

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/identity"
)

func mk(t *testing.T, name string) *identity.Device {
	t.Helper()
	d, err := identity.Generate(name)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRoundTripAndTamper(t *testing.T) {
	a, b, c := mk(t, "a"), mk(t, "b"), mk(t, "c")
	h := Header{Seq: 1, TS: "2026-01-01T00:00:00Z", Repo: "r", Kind: KindLog}
	env, err := Seal(a, []identity.Card{b.Card}, h, []byte(`{"hello":"world"}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := Encode(env)
	got, err := Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifySignature(got, a.Card.SignKey()); err != nil {
		t.Fatal(err)
	}
	pt, err := Open(got, b)
	if err != nil || !bytes.Equal(pt, []byte(`{"hello":"world"}`)) {
		t.Fatalf("recipient could not read: %v", err)
	}
	if _, err := Open(got, a); err != nil {
		t.Fatalf("sender should read own outbox: %v", err)
	}
	if _, err := Open(got, c); err == nil {
		t.Fatal("a device that is not a recipient must not open the envelope")
	}
	// wrong sender key
	if err := VerifySignature(got, b.Card.SignKey()); err == nil {
		t.Fatal("signature verified under the wrong key")
	}
	// tamper with each signed part
	for name, mut := range map[string]func(*Envelope){
		"seq":  func(e *Envelope) { e.Seq++ },
		"prev": func(e *Envelope) { e.Prev = "x" },
		"repo": func(e *Envelope) { e.Repo = "other" },
		"to":   func(e *Envelope) { e.To = append(e.To, c.Card.DeviceID) },
		"ct":   func(e *Envelope) { e.CT = append([]byte{}, e.CT...); e.CT[len(e.CT)-1] ^= 1 },
		"id":   func(e *Envelope) { e.ID = "00" },
	} {
		cp := *got
		cp.To = append([]string{}, got.To...)
		mut(&cp)
		if err := VerifySignature(&cp, a.Card.SignKey()); err == nil {
			t.Errorf("tampering with %s was not detected", name)
		}
	}
}

func TestDecodeIsStrict(t *testing.T) {
	a := mk(t, "a")
	env, _ := Seal(a, nil, Header{Seq: 1, TS: "t", Repo: "r", Kind: KindLog}, []byte("x"))
	raw, _ := Encode(env)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	m["attachment"] = "AAAA"
	bad, _ := json.Marshal(m)
	if _, err := Decode(bad); err == nil {
		t.Fatal("unknown field accepted")
	}
	if _, err := Decode(append(raw, []byte(strings200k)...)); err == nil {
		t.Fatal("oversize envelope accepted")
	}
}

var strings200k = string(bytes.Repeat([]byte("A"), 200<<10))

func TestCardAndPairing(t *testing.T) {
	a := mk(t, "arthur")
	s := identity.InviteString(a.Card)
	c, err := identity.ParseInvite(s)
	if err != nil || c.DeviceID != a.Card.DeviceID {
		t.Fatalf("invite round trip failed: %v", err)
	}
	c.Name = "mallory"
	if err := identity.VerifyCard(c); err == nil {
		t.Fatal("edited card still verifies")
	}
	if identity.Fingerprint(a.Card) == identity.Fingerprint(mk(t, "b").Card) {
		t.Fatal("fingerprints collide")
	}
}
