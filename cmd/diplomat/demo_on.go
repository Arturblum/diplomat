//go:build demo

package main

// demoMode is true only in binaries built with `-tags demo` (scripts/demo.sh). It lets the demo run
// `ratify`/`reject` unattended. Release binaries are built WITHOUT this tag and always require an
// interactive terminal and a typed confirmation.
const demoMode = true
