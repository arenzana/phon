// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"os"
	"path/filepath"
	"strings"

	"phon/internal/store"
)

// Clip lengths (seconds), as the editors allow.
const (
	MinLength = 5
	MaxLength = 90
)

// ErrNotDownloaded: the server has no copy of that part of the episode yet.
var ErrNotDownloaded = errors.New("this part of the episode hasn't downloaded yet")

// RequestError is a bad request: the message says what is wrong.
type RequestError struct{ Msg string }

func (e *RequestError) Error() string { return e.Msg }

// Request is what the web asks for.
type Request struct {
	Start    float64 `json:"start"`
	End      float64 `json:"end"`
	Format   string  `json:"format"`
	Captions bool    `json:"captions"`
}

// Result is a made clip. The caller serves Path and removes Dir.
type Result struct {
	Dir, Path, Name, Type string
}

// Maker makes clips of a user's episodes from the stored originals.
type Maker struct {
	Store *store.Store
	// Art returns a cached square JPEG of an image URL.
	Art func(ctx context.Context, imageURL string, want int) (string, error)
	// Fetch queues the episode's original for download.
	Fetch  func(userID, episodeID int64)
	FFmpeg string
	TmpDir string // "" = the system's
}

// Make renders the clip. The caller has checked that the user may see the episode.
func (m *Maker) Make(ctx context.Context, userID, episodeID int64, req Request) (Result, error) {
	ep, err := m.Store.EpisodeFor(userID, episodeID)
	if err != nil {
		return Result{}, err
	}
	switch req.Format {
	case Square, Story, Audio:
	case "":
		req.Format = Square
	default:
		return Result{}, &RequestError{"format is square, story or audio"}
	}
	length := req.End - req.Start
	if req.Start < 0 || math.IsNaN(length) || length < MinLength-0.05 || length > MaxLength+0.05 {
		return Result{}, &RequestError{fmt.Sprintf("a clip is %d to %d seconds", MinLength, MaxLength)}
	}
	asset, err := m.Store.Asset(episodeID)
	if err == nil {
		if _, serr := os.Stat(asset.Path); serr != nil {
			err = serr
		}
	}
	if err != nil {
		if m.Fetch != nil {
			m.Fetch(userID, episodeID)
		}
		return Result{}, ErrNotDownloaded
	}
	if d := asset.Duration; d > 0 && req.End > d+0.5 {
		return Result{}, &RequestError{"the clip ends after the episode"}
	}
	var pal Palette
	json.Unmarshal(ep.Palette, &pal)
	card := &Card{Format: req.Format, Show: ep.ShowTitle, Title: ep.Title, Tones: ToneSet(pal),
		Start: req.Start, End: req.End, Captions: req.Captions && req.Format != Audio}
	artPath := ""
	if m.Art != nil && ep.ImageURL != "" {
		if p, err := m.Art(ctx, ep.ImageURL, 600); err == nil {
			artPath = p
			if f, err := os.Open(p); err == nil {
				card.Art, _, _ = image.Decode(f)
				f.Close()
			}
		}
	}
	if cs, err := m.Store.Chapters(userID, episodeID); err == nil {
		for i, c := range cs {
			if req.Start >= c.Start && (c.End <= c.Start || req.Start < c.End) {
				card.Chapter = fmt.Sprintf("Chapter %d, %s", i+1, c.Title)
			}
		}
	}
	if card.Captions {
		card.Captions = false
		if t, err := m.Store.TranscriptFor(userID, episodeID, ""); err == nil && t.Timed {
			m.Store.ResolveSpeakers(userID, &t)
			card.Words, card.Breaks, card.Speakers = Words(t.Segments, req.Start, req.End)
			card.Captions = len(card.Words) > 0
		}
	}
	dir, err := os.MkdirTemp(m.TmpDir, "phon-clip-")
	if err != nil {
		return Result{}, err
	}
	ext, ctype := ".mp4", "video/mp4"
	if req.Format == Audio {
		ext, ctype = ".m4a", "audio/mp4"
	}
	out := filepath.Join(dir, "clip"+ext)
	if err := Render(ctx, m.FFmpeg, card, asset.Path, artPath, out); err != nil {
		os.RemoveAll(dir)
		return Result{}, err
	}
	return Result{Dir: dir, Path: out, Name: FileName(ep.Title, req.Start, ext), Type: ctype}, nil
}

// FileName is "<Episode title>, <m:ss><ext>", without characters file
// systems refuse.
func FileName(title string, start float64, ext string) string {
	title = strings.Map(func(r rune) rune {
		if r == ':' {
			return '∶' // looks the same; a colon is refused or shown as / in file names
		}
		if strings.ContainsRune(`/\*?"<>|`, r) || r < 32 {
			return ' '
		}
		return r
	}, title)
	title = strings.Join(strings.Fields(title), " ")
	if len([]rune(title)) > 120 {
		title = string([]rune(title)[:120])
	}
	if title == "" {
		title = "Clip"
	}
	return title + ", " + strings.ReplaceAll(Clock(start), ":", "∶") + ext
}
