//go:build !devsqlite

package store

import (
	"database/sql/driver"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/fstest"

	"modernc.org/sqlite"
)

// Abrupt exit inside the migration runner without a rollback or clean
// WAL checkpoint. The stop hook only exists in the child test process.
func TestMigrationCrashRecovery(t *testing.T) {
	const exitCode = 47
	const upgrade = "ALTER TABLE stays ADD COLUMN revision INTEGER DEFAULT 0; UPDATE stays SET revision=revision+1;"
	if os.Getenv("HMS_TEST_CRASH_MIGRATION") == "yes" {
		if err := sqlite.RegisterScalarFunction("stop_during_upgrade", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			os.Exit(exitCode)
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		db, err := Open("fixture.db")
		if err != nil {
			t.Fatal(err)
		}
		t.Fatal("expected abrupt termination", Migrate(db, fstest.MapFS{"002.sql": {Data: []byte(upgrade + " SELECT stop_during_upgrade();")}}))
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "fixture.db")
	db, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	scripts := fstest.MapFS{"001.sql": {Data: []byte("CREATE TABLE stays(id INTEGER PRIMARY KEY); INSERT INTO stays VALUES(19),(37);")}}
	if err := Migrate(db, scripts); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.CommandContext(t.Context(), exe, "-test.run=^TestMigrationCrashRecovery$")
	child.Dir = dir
	child.Env = append(os.Environ(), "HMS_TEST_CRASH_MIGRATION=yes")
	out, err := child.CombinedOutput()
	var stopped *exec.ExitError
	if !errors.As(err, &stopped) || stopped.ExitCode() != exitCode {
		t.Fatalf("child: %v %s", err, out)
	}
	db, err = Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	check := func(sql string, want int) {
		t.Helper()
		var got int
		if err := db.QueryRow(sql).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d want %d: %v", sql, got, want, err)
		}
	}
	check("SELECT count(*) FROM schema_migrations", 1)
	check("SELECT count(*) FROM pragma_table_info('stays') WHERE name='revision'", 0)
	check("SELECT count(*) FROM stays WHERE id IN (19,37)", 2)
	scripts["002.sql"] = &fstest.MapFile{Data: []byte(upgrade)}
	for range 2 {
		if err := Migrate(db, scripts); err != nil {
			t.Fatal(err)
		}
		check("SELECT count(*) FROM schema_migrations", 2)
		check("SELECT count(*) FROM stays WHERE revision=1 AND id IN (19,37)", 2)
		check("SELECT count(*) FROM pragma_integrity_check WHERE integrity_check!='ok'", 0)
	}
}
