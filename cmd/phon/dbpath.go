// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// The database is phon.db in the data directory. Servers from before the
// rename have wilco.db: the server renames it (and its -wal and -shm files)
// once at start-up, before opening it. Commands run beside a live server
// (phon push, phon auth…) never rename: they open whichever file is there.

const dbName, oldDBName = "phon.db", "wilco.db"

// dbPath returns the database path for a command run beside the server.
func dbPath(dataDir string) string {
	p := filepath.Join(dataDir, dbName)
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		if old := filepath.Join(dataDir, oldDBName); exists(old) {
			return old
		}
	}
	return p
}

// migrateDBName renames wilco.db to phon.db when only the old one exists.
// Called by the server before it opens the database. It returns the path
// to open, and whether it renamed.
func migrateDBName(dataDir string) (string, bool, error) {
	p, old := filepath.Join(dataDir, dbName), filepath.Join(dataDir, oldDBName)
	if exists(p) || !exists(old) {
		return p, false, nil
	}
	// The -wal and -shm first: a crash half-way leaves wilco.db, which is
	// still found, and SQLite rebuilds a missing -shm.
	for _, sfx := range []string{"-wal", "-shm"} {
		if exists(old + sfx) {
			if err := os.Rename(old+sfx, p+sfx); err != nil {
				return old, false, err
			}
		}
	}
	if err := os.Rename(old, p); err != nil {
		// Put the journal files back so the old name stays consistent.
		for _, sfx := range []string{"-wal", "-shm"} {
			if exists(p + sfx) {
				os.Rename(p+sfx, old+sfx)
			}
		}
		return old, false, err
	}
	return p, true, nil
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
