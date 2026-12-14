package store_test

import (
	"fmt"
	"io/fs"
	"os"
	"sort"
	"testing"
)

// Migrations must use the next free number (AGENTS.md rule 10). A gap means
// a branch picked a number from an old, unmerged branch; a later migration
// could then fill the gap and run after newer ones on hotels already
// upgraded.
func TestMigrationsAreNumberedWithoutGaps(t *testing.T) {
	for _, dir := range []string{"../hotel/migrations", "../cloud/migrations"} {
		names, err := fs.Glob(os.DirFS(dir), "*.sql")
		if err != nil || len(names) == 0 {
			t.Fatal(dir, err)
		}
		sort.Strings(names)
		for i, name := range names {
			if want := fmt.Sprintf("%04d_", i+1); len(name) < 5 || name[:5] != want {
				t.Errorf("%s: %s should start with %s (next free number)", dir, name, want)
			}
		}
	}
}
