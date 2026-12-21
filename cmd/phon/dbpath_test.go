// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMigrateDBName(t *testing.T) {
	d := t.TempDir()
	write := func(n, s string) { os.WriteFile(filepath.Join(d, n), []byte(s), 0o600) }
	read := func(n string) string { b, _ := os.ReadFile(filepath.Join(d, n)); return string(b) }

	// Nothing yet: a fresh server makes phon.db.
	if p, moved, err := migrateDBName(d); err != nil || moved || filepath.Base(p) != "phon.db" {
		t.Fatalf("fresh: %s %v %v", p, moved, err)
	}
	// An old server: wilco.db with its WAL is renamed, contents intact.
	write("wilco.db", "db")
	write("wilco.db-wal", "wal")
	if filepath.Base(dbPath(d)) != "wilco.db" {
		t.Fatal("a command beside the server should still open wilco.db before the rename")
	}
	p, moved, err := migrateDBName(d)
	if err != nil || !moved || filepath.Base(p) != "phon.db" || read("phon.db") != "db" || read("phon.db-wal") != "wal" || exists(filepath.Join(d, "wilco.db")) {
		t.Fatalf("rename: %s %v %v", p, moved, err)
	}
	if filepath.Base(dbPath(d)) != "phon.db" {
		t.Fatal("after the rename commands open phon.db")
	}
	// Both present (someone restored an old copy): phon.db wins, nothing moves.
	write("wilco.db", "old")
	if p, moved, _ := migrateDBName(d); moved || filepath.Base(p) != "phon.db" || read("phon.db") != "db" {
		t.Fatalf("both: %s %v", p, moved)
	}
}
