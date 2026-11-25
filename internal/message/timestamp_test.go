package message_test

import (
	"testing"

	"github.com/Arturblum/agent-diplomat/internal/message"
)

// RFC3339Nano drops trailing zeros, so string order is not time order.
func TestTSLessComparesTimesNotStrings(t *testing.T) {
	earlier, later := "2026-11-25T10:00:05.12345Z", "2026-11-25T10:00:05.123451Z"
	if earlier < later {
		t.Fatal("precondition: these strings must sort the wrong way")
	}
	if !message.TSLess(earlier, later) || message.TSLess(later, earlier) {
		t.Fatal("TSLess must order by time")
	}
	if !message.TSLess("2026-11-25T10:00:05Z", "2026-11-25T10:00:05.5Z") {
		t.Fatal("seconds-only and nanosecond timestamps must compare by time")
	}
	if !message.TSLess("garbage", "2026-11-25T10:00:05Z") {
		t.Fatal("an unparsable timestamp sorts first")
	}
}
