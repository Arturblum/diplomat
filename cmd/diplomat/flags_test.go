package main

import "testing"

// A typo must never fall back silently to a default (review finding: `ratify T --optoin b`).
func TestParseFlagsIsStrict(t *testing.T) {
	if _, err := parseFlags([]string{"T", "--optoin", "b"}, 1, []string{"--option", "--note"}); err == nil {
		t.Fatal("an unknown flag must be an error")
	}
	if _, err := parseFlags([]string{"--autonomy"}, 0, []string{"--autonomy"}); err == nil {
		t.Fatal("a flag without its value must be an error, not a panic")
	}
	if _, err := parseFlags([]string{"T", "extra"}, 1, []string{"--option"}); err == nil {
		t.Fatal("a stray positional argument must be an error")
	}
	f, err := parseFlags([]string{"T", "--option", "b", "--quiet", "--option", "c"}, 1, []string{"--option"}, "--quiet")
	if err != nil {
		t.Fatal(err)
	}
	if f.positional[0] != "T" || f.get("--option") != "c" || len(f.all("--option")) != 2 || !f.on("--quiet") {
		t.Fatalf("parsed wrong: %+v", f)
	}
	var n int
	if err := (&flagSet{values: map[string][]string{"--max-rounds": {"x"}}}).intValue("--max-rounds", &n); err == nil {
		t.Fatal("a non-numeric value must be an error")
	}
}
