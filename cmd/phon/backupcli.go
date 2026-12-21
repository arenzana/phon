// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"phon/internal/store"
)

// backupCLI: phon backup FILE writes a consistent copy of the database,
// safe while the server runs. Keep PHON_MASTER_KEY with your backups:
// feed URLs and keys in the database are encrypted with it.
func backupCLI(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: phon backup FILE (for example /data/backups/phon-$(date +%F).db)")
	}
	out, err := filepath.Abs(args[0])
	if err != nil {
		return err
	}
	if _, err := os.Stat(out); err == nil {
		return fmt.Errorf("%s already exists", out)
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath(cfg.DataDir), cfg.MasterKey)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.BackupTo(out); err != nil {
		return err
	}
	fi, err := os.Stat(out)
	if err != nil {
		return err
	}
	fmt.Printf("backed up to %s (%d bytes); keep PHON_MASTER_KEY with it\n", out, fi.Size())
	return nil
}
