package main

import (
	"bytes"
	"os"
	"testing"
)

// The logo files are what this program draws (T138): one changed by hand, or
// a change here without a run, would leave two logos about.
func TestLogoFilesAreUpToDate(t *testing.T) {
	for name, want := range files() {
		got, err := os.ReadFile("../../" + name)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s isn't what cmd/icons draws (%v): run go run ./cmd/icons", name, err)
		}
	}
}
