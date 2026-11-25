package main

import "testing"

// Review finding 5: the unattended-ratify seam must not exist in release builds.
// This test runs without the `demo` tag, exactly like a release build.
func TestUnattendedRatifyIsDemoBuildOnly(t *testing.T) {
	if demoMode {
		t.Fatal("demoMode is on in a build without -tags demo: release binaries could ratify unattended")
	}
}
