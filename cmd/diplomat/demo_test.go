package main

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestDemoScript runs the whole end-to-end demo (both scenarios, real binary, two identities, a
// real git remote) and fails if any assertion in it fails. Skipped with -short or without bash.
func TestDemoScript(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping the end-to-end demo in -short mode")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	cmd := exec.Command(bash, "../../scripts/demo.sh")
	done := make(chan struct{})
	var out []byte
	go func() { out, err = cmd.CombinedOutput(); close(done) }()
	select {
	case <-done:
	case <-time.After(8 * time.Minute):
		_ = cmd.Process.Kill()
		t.Fatal("demo timed out")
	}
	if err != nil || !strings.Contains(string(out), "DEMO OK") {
		tail := string(out)
		if len(tail) > 3000 {
			tail = tail[len(tail)-3000:]
		}
		t.Fatalf("demo failed: %v\n%s", err, tail)
	}
}
