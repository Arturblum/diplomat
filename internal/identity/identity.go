// Package identity manages a device's keys, its public "card", and pairing strings.
//
// A device has an Ed25519 signing key and an age X25519 identity (for encryption).
// Cards found in a git remote are discovery only: nothing is trusted until the human pairs.
package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"filippo.io/age"
)

var (
	deviceIDRe = regexp.MustCompile(`^[a-z2-7]{20}$`)
	// Display names are peer-controlled text that ends up in agent hook context, so they get a strict grammar.
	nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._\-]{0,31}$`)
)

// ValidDeviceID reports whether s has the shape of a device id.
func ValidDeviceID(s string) bool { return deviceIDRe.MatchString(s) }

// Card is the public identity of a device. It is self-signed.
type Card struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name"`
	SignPub  string `json:"signPub"` // base64 Ed25519 public key
	AgePub   string `json:"agePub"`  // age1... recipient string
	Created  string `json:"created"`
	Sig      string `json:"sig"` // base64 Ed25519 signature over the card body
}

// Device holds the private material of this machine.
type Device struct {
	Card     Card
	SignPriv ed25519.PrivateKey
	AgeID    *age.X25519Identity
}

type diskDevice struct {
	Card     Card   `json:"card"`
	SignPriv string `json:"signPriv"`
	AgeID    string `json:"ageIdentity"`
}

// DeviceIDFor derives the device id from a signing public key.
func DeviceIDFor(pub ed25519.PublicKey) string {
	h := sha256.Sum256(pub)
	return strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(h[:]))[:20]
}

func cardBody(c Card) []byte {
	// Fixed layout: signature never covers itself.
	return []byte(fmt.Sprintf("diplomat-card-v1\n%s\n%s\n%s\n%s\n%s", c.DeviceID, c.Name, c.SignPub, c.AgePub, c.Created))
}

// Generate creates a brand-new device identity.
func Generate(name string) (*Device, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	ageID, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, err
	}
	c := Card{
		DeviceID: DeviceIDFor(pub),
		Name:     name,
		SignPub:  base64.StdEncoding.EncodeToString(pub),
		AgePub:   ageID.Recipient().String(),
		Created:  time.Now().UTC().Format(time.RFC3339),
	}
	c.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, cardBody(c)))
	return &Device{Card: c, SignPriv: priv, AgeID: ageID}, nil
}

// VerifyCard checks that a card is internally consistent and self-signed.
func VerifyCard(c Card) error {
	pub, err := base64.StdEncoding.DecodeString(c.SignPub)
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("card: bad signing key")
	}
	if !ValidDeviceID(c.DeviceID) || c.DeviceID != DeviceIDFor(pub) {
		return errors.New("card: device id does not match key")
	}
	if !nameRe.MatchString(c.Name) {
		return errors.New("card: bad name (letters, digits, space . _ - only, up to 32 characters)")
	}
	if _, err := age.ParseX25519Recipient(c.AgePub); err != nil {
		return errors.New("card: bad age recipient")
	}
	sig, err := base64.StdEncoding.DecodeString(c.Sig)
	if err != nil || !ed25519.Verify(pub, cardBody(c), sig) {
		return errors.New("card: bad signature")
	}
	return nil
}

// SignKey returns the public signing key of a verified card.
func (c Card) SignKey() ed25519.PublicKey {
	pub, _ := base64.StdEncoding.DecodeString(c.SignPub)
	return ed25519.PublicKey(pub)
}

// Fingerprint is what two humans compare out-of-band when pairing: 20 hex chars (80 bits) in groups.
func Fingerprint(c Card) string {
	h := sha256.Sum256([]byte(c.SignPub + "|" + c.AgePub))
	s := hex.EncodeToString(h[:10])
	return strings.ToUpper(s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20])
}

// Save writes the device to dir/identity.json with user-only permissions.
func (d *Device) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(diskDevice{Card: d.Card, SignPriv: base64.StdEncoding.EncodeToString(d.SignPriv), AgeID: d.AgeID.String()}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "identity.json"), b, 0o600)
}

// Load reads the device from dir/identity.json and verifies it.
func Load(dir string) (*Device, error) {
	b, err := os.ReadFile(filepath.Join(dir, "identity.json"))
	if err != nil {
		return nil, fmt.Errorf("no identity in %s (run `diplomat init`): %w", dir, err)
	}
	var dd diskDevice
	if err := json.Unmarshal(b, &dd); err != nil {
		return nil, err
	}
	priv, err := base64.StdEncoding.DecodeString(dd.SignPriv)
	if err != nil || len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("identity: corrupt signing key")
	}
	ageID, err := age.ParseX25519Identity(dd.AgeID)
	if err != nil {
		return nil, errors.New("identity: corrupt age identity")
	}
	if err := VerifyCard(dd.Card); err != nil {
		return nil, err
	}
	return &Device{Card: dd.Card, SignPriv: ed25519.PrivateKey(priv), AgeID: ageID}, nil
}

// Sign signs msg with the device's Ed25519 key.
func (d *Device) Sign(msg []byte) []byte { return ed25519.Sign(d.SignPriv, msg) }

const pairPrefix = "dpl1:"

// InviteString encodes a card for copy/paste. It holds only public keys.
func InviteString(c Card) string {
	b, _ := json.Marshal(c)
	return pairPrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ParseInvite decodes and verifies a pairing string.
func ParseInvite(s string) (Card, error) {
	var c Card
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, pairPrefix) || len(s) > 2048 {
		return c, errors.New("not a diplomat pairing string")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(s, pairPrefix))
	if err != nil {
		return c, errors.New("pairing string: bad encoding")
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, errors.New("pairing string: bad card")
	}
	return c, VerifyCard(c)
}
