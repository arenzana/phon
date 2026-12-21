// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"phon/internal/media"
	"phon/internal/render"
	"phon/internal/store"
)

// chaptersCLI: `phon chapters embedded` reads the chapters embedded in every
// stored original (ID3 CHAP, MP4 chapter tracks) and stores them. Reading
// only, no AI. New downloads get this in their analysis job.
func chaptersCLI(args []string) error {
	if len(args) != 1 || args[0] != "embedded" {
		return errors.New("usage: phon chapters embedded")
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
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m := &media.Manager{Store: st, Renderer: &render.Renderer{Log: log}, Dir: filepath.Join(cfg.DataDir, "media"), Log: log}
	ids, err := st.AssetEpisodes()
	if err != nil {
		return err
	}
	var withChapters, chapters, images, changed int
	for _, id := range ids {
		a, err := st.Asset(id)
		if err != nil {
			continue
		}
		if _, err := os.Stat(a.Path); err != nil {
			continue
		}
		r, err := m.ReadEmbeddedChapters(context.Background(), id, a.Path)
		if err != nil {
			fmt.Printf("episode %d: %v\n", id, err)
			continue
		}
		if r.Chapters > 0 {
			withChapters++
			fmt.Printf("episode %d: %d chapters, %d images%s\n", id, r.Chapters, r.Images, map[bool]string{true: " (stored)", false: ""}[r.Changed])
		}
		chapters += r.Chapters
		images += r.Images
		if r.Changed {
			changed++
		}
	}
	fmt.Printf("%d originals read: %d with embedded chapters (%d chapters, %d with images), %d updated\n",
		len(ids), withChapters, chapters, images, changed)
	return nil
}
