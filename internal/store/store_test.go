package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/identity"
	"github.com/Arturblum/agent-diplomat/internal/message"
)

// A crash in the middle of a write leaves half a line. The next record must not be glued to it:
// both would become unreadable, and readers skip unreadable lines silently.
func TestHalfWrittenLineDoesNotSwallowTheNextRecord(t *testing.T) {
	r := &Repo{Dir: t.TempDir()}
	msg := &message.Message{Type: message.TypeFYI}
	if err := r.AppendInbox(Record{ID: "one", Msg: msg}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(r.Dir, "inbox.jsonl"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"id":"half-writ`); err != nil {
		t.Fatal(err)
	}
	f.Close()

	if err := r.AppendInbox(Record{ID: "two", Msg: msg}); err != nil {
		t.Fatal(err)
	}
	in, err := r.Inbox()
	if err != nil {
		t.Fatal(err)
	}
	if len(in) != 2 || in[0].ID != "one" || in[1].ID != "two" {
		t.Fatalf("the record after a half-written line was lost: %+v", in)
	}
}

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
