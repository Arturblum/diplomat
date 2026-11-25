package store

import (
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/identity"
)

// Review finding 11: display names are self-chosen, so a second peer may not reuse one.
func TestDuplicateDisplayNameIsRefused(t *testing.T) {
	h, _ := Open(t.TempDir())
	a, _ := identity.Generate("dana")
	b, _ := identity.Generate("Dana")
	if err := h.AddPeer(a.Card, "repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.AddPeer(b.Card, "repo"); err == nil {
		t.Fatal("a second peer with the same display name was accepted")
	}
	// re-pairing the same device is fine
	if err := h.AddPeer(a.Card, "repo"); err != nil {
		t.Fatal(err)
	}
}
