// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"net/http"
	"os"
	"phon/internal/ua"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "image/gif"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// Artwork is served from the server's own cache, resized: publishers ship
// 3000 px covers, the phone needs a few hundred; and the listener's address
// never reaches the publisher's image host.

// ArtSizes are the widths kept on disk; a request gets the smallest that covers it.
var ArtSizes = []int{96, 192, 384, 768, 1400}

const maxArtBytes = 32 << 20

// artLocks serialise work on one image: a fixed set of locks picked by the
// key's hash (a map of one lock per URL ever seen only grew).
var artLocks [64]sync.Mutex

func artLock(key string) *sync.Mutex {
	h := 0
	for i := 0; i < len(key); i++ {
		h = h*31 + int(key[i])
	}
	return &artLocks[uint(h)%uint(len(artLocks))]
}

func artSize(want int) int {
	for _, s := range ArtSizes {
		if s >= want {
			return s
		}
	}
	return ArtSizes[len(ArtSizes)-1]
}

// Art returns the path of a cached square JPEG of the image at imageURL, at
// least `want` pixels wide (never larger than the original).
func (m *Manager) Art(ctx context.Context, imageURL string, want int) (string, error) {
	if imageURL == "" {
		return "", os.ErrNotExist
	}
	size := artSize(want)
	sum := sha256.Sum256([]byte(imageURL))
	key := hex.EncodeToString(sum[:12])
	path := func(s int) string { return m.path("art", key+"-"+strconv.Itoa(s)+".jpg") }
	if _, err := os.Stat(path(size)); err == nil {
		return path(size), nil
	}
	mu := artLock(key)
	mu.Lock()
	defer mu.Unlock()
	if _, err := os.Stat(path(size)); err == nil {
		return path(size), nil
	}
	if _, err := os.Stat(m.path("art", key+".missing")); err == nil {
		return "", os.ErrNotExist
	}
	raw, err := m.artBytes(ctx, imageURL, key)
	if err != nil {
		return "", err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || len(raw) > maxArtBytes || cfg.Width*cfg.Height > 64_000_000 {
		os.WriteFile(m.path("art", key+".missing"), nil, 0o640)
		return "", os.ErrNotExist
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		os.WriteFile(m.path("art", key+".missing"), nil, 0o640)
		return "", os.ErrNotExist
	}
	// Centre-crop to a square, then write every size (the decode is the
	// expensive part, so do it once).
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	crop := image.Rect(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2, b.Min.X+(b.Dx()-side)/2+side, b.Min.Y+(b.Dy()-side)/2+side)
	for _, s := range ArtSizes {
		out := min(s, side) // never upscale
		dst := image.NewRGBA(image.Rect(0, 0, out, out))
		draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
		draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Over, nil)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 84}); err != nil {
			return "", err
		}
		tmp := path(s) + ".part"
		if err := os.WriteFile(tmp, buf.Bytes(), 0o640); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, path(s)); err != nil {
			return "", err
		}
	}
	return path(size), nil
}

// ServeArt sends cached artwork for an image URL. The caller has checked the
// user may see the show or episode it belongs to.
func (m *Manager) ServeArt(w http.ResponseWriter, r *http.Request, imageURL string) {
	want, _ := strconv.Atoi(r.URL.Query().Get("s"))
	if want <= 0 {
		want = 384
	}
	p, err := m.Art(r.Context(), imageURL, want)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "artwork is not available", http.StatusBadGateway)
		}
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// A show can change its artwork under the same URL: browsers keep it a
	// day; the service worker serves its copy and refreshes it behind.
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, p)
}

// artBytes gets the original picture: a picture kept on the server
// (embedded chapter art), or a fetch from the publisher.
func (m *Manager) artBytes(ctx context.Context, imageURL, key string) ([]byte, error) {
	if strings.HasPrefix(imageURL, embeddedPrefix) {
		return m.embeddedImage(imageURL)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, os.ErrNotExist
	}
	req.Header.Set("User-Agent", ua.String())
	res, err := m.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("artwork fetch failed: %s", errKind(err))
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone {
			os.WriteFile(m.path("art", key+".missing"), nil, 0o640) // do not ask again (a 429 or 403 may pass)
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("artwork: status %d", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxArtBytes+1))
	if err != nil {
		return nil, fmt.Errorf("artwork fetch interrupted: %s", errKind(err))
	}
	return raw, nil
}
