// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"strings"

	"phon/internal/embedded"
	"phon/internal/store"
)

// Chapters the publisher embedded in the file (ID3 CHAP in MP3, chapter
// tracks in MP4): read from every stored original, source "id3". They rank
// below the feed's podcast:chapters and above chapters from show notes and
// generated ones (store.Chapters). Their pictures are kept on the server and
// served like any artwork, through /api/art/chapter/{id}.

// embeddedPrefix marks a chapter image_url that names a picture kept on the
// server (media/chapart/<sha256>.img), not an address to fetch.
const embeddedPrefix = "embedded:"

// EmbeddedResult says what reading one episode found.
type EmbeddedResult struct {
	Chapters, Images int
	Changed          bool
}

// ReadEmbeddedChapters reads the chapters inside an episode's stored
// original and stores them as source "id3" when they differ from what is
// there (replacing loses listeners' choices on them, so only then). Reading
// only: no AI.
func (m *Manager) ReadEmbeddedChapters(ctx context.Context, episodeID int64, path string) (EmbeddedResult, error) {
	var res EmbeddedResult
	cs, err := embedded.Read(ctx, path, m.Renderer.FFprobe, m.Renderer.FFmpeg)
	if err != nil {
		return res, err
	}
	var want []store.NewChapter
	for i, c := range cs {
		end := c.End
		if end == 0 && i+1 < len(cs) {
			end = cs[i+1].Start
		}
		title := strings.TrimSpace(c.Title)
		if title == "" {
			continue
		}
		nc := store.NewChapter{Kind: "content", Title: title, URL: c.URL, Start: round3(c.Start), End: round3(end)}
		if len(c.Image) > 0 {
			if u, err := m.keepChapterImage(c.Image); err == nil {
				nc.ImageURL = u
				res.Images++
			}
		}
		want = append(want, nc)
	}
	res.Chapters = len(want)
	have, err := m.Store.SourceChapters(episodeID, "id3")
	if err != nil {
		return res, err
	}
	if sameChapters(have, want) {
		return res, nil
	}
	if err := m.Store.ReplaceChapters(episodeID, "id3", want); err != nil {
		return res, err
	}
	res.Changed = true
	if m.Log != nil {
		m.Log.Info("embedded chapters", "episode", episodeID, "chapters", res.Chapters, "images", res.Images)
	}
	return res, nil
}

// keepChapterImage stores a picture by its hash (one file however many
// chapters or episodes use it) and returns its image_url.
func (m *Manager) keepChapterImage(b []byte) (string, error) {
	sum := sha256.Sum256(b)
	key := hex.EncodeToString(sum[:])
	p := m.path("chapart", key+".img")
	if _, err := os.Stat(p); err == nil {
		return embeddedPrefix + key, nil
	}
	if err := os.MkdirAll(m.path("chapart"), 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(p+".part", b, 0o640); err != nil {
		return "", err
	}
	if err := os.Rename(p+".part", p); err != nil {
		return "", err
	}
	return embeddedPrefix + key, nil
}

// embeddedImage reads a kept picture named by an image_url.
func (m *Manager) embeddedImage(imageURL string) ([]byte, error) {
	key := strings.TrimPrefix(imageURL, embeddedPrefix)
	if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(m.path("chapart", key+".img"))
}

func sameChapters(a, b []store.NewChapter) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Kind != y.Kind || x.Title != y.Title || x.URL != y.URL || x.ImageURL != y.ImageURL || x.Start != y.Start || x.End != y.End {
			return false
		}
	}
	return true
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
