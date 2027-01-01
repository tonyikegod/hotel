//go:build setuptest_broken

package main

import (
	"fmt"
	"os"
	"slices"
)

// A release that can't start, for one test of the Windows setup
// (tools/setupcheck): setup must put the old one back. Never in a build that
// anyone is given: only this tag brings it in.
func init() {
	if len(os.Args) > 1 && os.Args[1] == "edge" && !slices.Contains(os.Args, "-setup-only") {
		fmt.Fprintln(os.Stderr, "broken on purpose, for a test")
		os.Exit(1)
	}
}
