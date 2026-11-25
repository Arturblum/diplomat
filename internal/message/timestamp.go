package message

import "time"

// TSLess reports whether timestamp a is earlier than b. Timestamps are stored as RFC 3339 strings,
// and RFC3339Nano drops trailing zeros, so string order is NOT time order ("05.12345Z" sorts after
// "05.123451Z"). Always compare through this function. An unparsable value sorts first.
func TSLess(a, b string) bool {
	ta, ea := time.Parse(time.RFC3339Nano, a)
	tb, eb := time.Parse(time.RFC3339Nano, b)
	switch {
	case ea != nil && eb != nil:
		return a < b
	case ea != nil:
		return true
	case eb != nil:
		return false
	}
	return ta.Before(tb)
}
