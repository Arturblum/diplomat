// Package envelope implements the signed, end-to-end-encrypted wire format that travels over an
// untrusted carrier (a git host). The payload is encrypted with age to every recipient; the sender
// then signs the canonical header plus the ciphertext with Ed25519, because age does not
// authenticate the sender. See D-012.
package envelope

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"

	"filippo.io/age"

	"github.com/Arturblum/agent-diplomat/internal/identity"
)

// Limits (THREAT_MODEL §4.2).
const (
	MaxEnvelope  = 64 << 10
	MaxPlaintext = 64 << 10
	Version      = 1
)

// Kinds of envelope.
const (
	KindLog      = "log"      // append-only message chain
	KindPresence = "presence" // replaceable latest beacon
)

// Header is the signed, cleartext part. Field order is the canonical order.
type Header struct {
	V    int      `json:"v"`
	From string   `json:"from"`
	Seq  uint64   `json:"seq"`
	Prev string   `json:"prev"`
	TS   string   `json:"ts"`
	Repo string   `json:"repo"`
	Kind string   `json:"kind"`
	To   []string `json:"to"`
}

// Envelope is the wire object.
type Envelope struct {
	Header
	ID  string `json:"id"`
	CT  []byte `json:"ct"`
	Sig []byte `json:"sig"`
}

func signedBytes(h Header, ct []byte) []byte {
	hb, _ := json.Marshal(h)
	sum := sha256.Sum256(ct)
	var b bytes.Buffer
	b.WriteString("diplomat-envelope-v1\n")
	b.Write(hb)
	b.WriteByte('\n')
	b.WriteString(hex.EncodeToString(sum[:]))
	return b.Bytes()
}

func computeID(sb, sig []byte) string {
	h := sha256.New()
	h.Write(sb)
	h.Write(sig)
	return hex.EncodeToString(h.Sum(nil))
}

// Seal encrypts inner to the recipients (and to the sender, so its own outbox stays readable),
// signs the result, and returns the envelope.
func Seal(dev *identity.Device, recipients []identity.Card, h Header, inner []byte) (*Envelope, error) {
	if len(inner) > MaxPlaintext {
		return nil, errors.New("plaintext too large")
	}
	seen := map[string]bool{}
	var agePubs []age.Recipient
	var ids []string
	add := func(c identity.Card) error {
		if seen[c.DeviceID] {
			return nil
		}
		seen[c.DeviceID] = true
		r, err := age.ParseX25519Recipient(c.AgePub)
		if err != nil {
			return fmt.Errorf("recipient %s: %w", c.DeviceID, err)
		}
		agePubs = append(agePubs, r)
		ids = append(ids, c.DeviceID)
		return nil
	}
	if err := add(dev.Card); err != nil {
		return nil, err
	}
	for _, c := range recipients {
		if err := add(c); err != nil {
			return nil, err
		}
	}
	sort.Strings(ids)
	var ct bytes.Buffer
	w, err := age.Encrypt(&ct, agePubs...)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(inner); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	h.V, h.From, h.To = Version, dev.Card.DeviceID, ids
	sb := signedBytes(h, ct.Bytes())
	sig := dev.Sign(sb)
	env := &Envelope{Header: h, CT: ct.Bytes(), Sig: sig, ID: computeID(sb, sig)}
	if raw, _ := json.Marshal(env); len(raw) > MaxEnvelope {
		return nil, errors.New("envelope too large")
	}
	return env, nil
}

// Encode serialises an envelope.
func Encode(e *Envelope) ([]byte, error) { return json.Marshal(e) }

// Decode parses an envelope strictly (size cap first, unknown fields rejected).
func Decode(raw []byte) (*Envelope, error) {
	if len(raw) > MaxEnvelope {
		return nil, errors.New("envelope too large")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var e Envelope
	if err := dec.Decode(&e); err != nil {
		return nil, fmt.Errorf("envelope: %w", err)
	}
	if dec.More() {
		return nil, errors.New("envelope: trailing data")
	}
	if e.V != Version {
		return nil, errors.New("envelope: unsupported version")
	}
	if !identity.ValidDeviceID(e.From) || len(e.To) == 0 || len(e.To) > 16 {
		return nil, errors.New("envelope: bad header")
	}
	for _, t := range e.To {
		if !identity.ValidDeviceID(t) {
			return nil, errors.New("envelope: bad recipient")
		}
	}
	if e.Kind != KindLog && e.Kind != KindPresence {
		return nil, errors.New("envelope: bad kind")
	}
	if len(e.Sig) != ed25519.SignatureSize || len(e.CT) == 0 {
		return nil, errors.New("envelope: bad signature or payload")
	}
	return &e, nil
}

// VerifySignature checks the signature against the sender's key and recomputes the id.
func VerifySignature(e *Envelope, senderKey ed25519.PublicKey) error {
	sb := signedBytes(e.Header, e.CT)
	if !ed25519.Verify(senderKey, sb, e.Sig) {
		return errors.New("envelope: bad signature")
	}
	if e.ID != computeID(sb, e.Sig) {
		return errors.New("envelope: id does not match content")
	}
	return nil
}

// Open decrypts a verified envelope with the local device. Call VerifySignature first.
func Open(e *Envelope, dev *identity.Device) ([]byte, error) {
	listed := false
	for _, t := range e.To {
		if t == dev.Card.DeviceID {
			listed = true
		}
	}
	if !listed {
		return nil, errors.New("envelope: not addressed to this device")
	}
	r, err := age.Decrypt(bytes.NewReader(e.CT), dev.AgeID)
	if err != nil {
		return nil, fmt.Errorf("envelope: cannot decrypt: %w", err)
	}
	pt, err := io.ReadAll(io.LimitReader(r, MaxPlaintext+1))
	if err != nil {
		return nil, fmt.Errorf("envelope: cannot decrypt: %w", err)
	}
	if len(pt) > MaxPlaintext {
		return nil, errors.New("envelope: plaintext too large")
	}
	return pt, nil
}
