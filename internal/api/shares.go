// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"phon/internal/store"
)

// Share links (design canvas ShareCards, SharePage, ShareFlow): a person taps
// Share and the server makes app.phon.fm/s/{id}, a public page with only
// what the feed publishes, plus link-preview and share-sheet images
// (/og/{id}.png, -sq.png, -story.png). A share records what was shared,
// never who shared it. Episodes of private feeds are never shared.

// ShareCard is what a card image shows. RenderShareCard draws it.
type ShareCard struct {
	Kind                   string // episode | moment | show | clip | quote
	Title, Show, Meta      string
	Kicker                 string // "" = the renderer's default for the kind
	ArtPath                string // a cached square JPEG, "" = the glyph tile
	Peaks                  []float64
	Duration, Start, End   float64
	Quote, Speaker, Attrib string
	Alt                    string // the written-out description (og:image:alt)
}

// Share card formats.
const (
	ShareOG     = "og"     // 1200 × 630
	ShareSquare = "square" // 1080 × 1080
	ShareStory  = "story"  // 1080 × 1920
)

// shareRenderVersion changes when the card drawing changes, so cached
// images get new URLs.
const shareRenderVersion = "1"

const maxQuoteRunes = 220

type shareInput struct {
	Kind      string  `json:"kind"`
	EpisodeID int64   `json:"episode_id"`
	ShowID    int64   `json:"show_id"`
	Start     float64 `json:"start"`
	End       float64 `json:"end"`
	Quote     string  `json:"quote"`
	Speaker   string  `json:"speaker"`
	Theme     string  `json:"theme"`
}

// shareFromInput checks what a person asks to share against what they can
// see, and returns the share to store with its public data.
func (s *Server) shareFromInput(user int64, in shareInput) (store.Share, store.SharePublic, error) {
	sh := store.Share{Kind: in.Kind, Theme: in.Theme, Start: in.Start, End: in.End}
	if !store.ShareKinds[sh.Kind] {
		return sh, store.SharePublic{}, bad("kind must be episode, moment, show, clip or quote")
	}
	switch sh.Theme {
	case "":
		sh.Theme = "light"
	case "light", "dark":
	default:
		return sh, store.SharePublic{}, bad("theme must be light or dark")
	}
	if sh.Kind == "show" {
		show := in.ShowID
		if show == 0 && in.EpisodeID != 0 {
			e, err := s.Store.EpisodeFor(user, in.EpisodeID)
			if err != nil {
				return sh, store.SharePublic{}, err
			}
			show = e.ShowID
		}
		if _, err := s.Store.SubscribedShow(user, show); err != nil {
			return sh, store.SharePublic{}, err
		}
		sh.ShowID, sh.Start, sh.End = show, 0, 0
		pub, err := s.Store.ShareSource(show, 0)
		return sh, pub, shareSourceErr(err)
	}
	if in.EpisodeID == 0 {
		return sh, store.SharePublic{}, bad("episode_id is required")
	}
	e, err := s.Store.EpisodeFor(user, in.EpisodeID)
	if err != nil {
		return sh, store.SharePublic{}, err
	}
	sh.ShowID, sh.EpisodeID = e.ShowID, e.ID
	pub, err := s.Store.ShareSource(e.ShowID, e.ID)
	if err != nil {
		return sh, pub, shareSourceErr(err)
	}
	dur := pub.Duration
	inRange := func(t float64) bool { return t >= 0 && (dur <= 0 || t <= dur+1) }
	switch sh.Kind {
	case "episode":
		sh.Start, sh.End = 0, 0
	case "moment":
		if !inRange(sh.Start) {
			return sh, pub, bad("start is outside the episode")
		}
		sh.End = 0
	case "clip", "quote":
		if !inRange(sh.Start) || !inRange(sh.End) || sh.End <= sh.Start {
			return sh, pub, bad("start and end must be a range inside the episode")
		}
		if sh.Kind == "clip" && sh.End-sh.Start > 300 {
			return sh, pub, bad("a clip is at most 5 minutes")
		}
	}
	if sh.Kind == "quote" {
		q := strings.TrimSpace(in.Quote)
		if q == "" {
			return sh, pub, bad("quote is required")
		}
		if len([]rune(q)) > maxQuoteRunes {
			return sh, pub, bad("a quote is at most %d characters", maxQuoteRunes)
		}
		t, err := s.Store.TranscriptFor(user, e.ID, "")
		if err != nil || !quoteInTranscript(t.Segments, q, sh.Start, sh.End) {
			return sh, pub, bad("the quote is not in this episode's transcript at that time")
		}
		sh.Quote = q
		sh.Speaker = strings.TrimSpace(in.Speaker)
		if len([]rune(sh.Speaker)) > 64 {
			return sh, pub, bad("speaker is at most 64 characters")
		}
	}
	return sh, pub, nil
}

func shareSourceErr(err error) error {
	if errors.Is(err, store.ErrPrivateFeed) {
		return bad("episodes of private feeds can't be shared")
	}
	return err
}

var notWord = regexp.MustCompile(`[^\p{L}\p{N}]+`)

// normWords lowercases and keeps letters and digits only, one space apart,
// so a quote matches its transcript whatever the punctuation and the
// ellipsis a client added.
func normWords(s string) string {
	s = strings.ReplaceAll(s, "…", " ")
	return strings.TrimSpace(notWord.ReplaceAllString(strings.ToLower(s), " "))
}

// quoteInTranscript reports whether q is a passage of the transcript text
// around [start, end] (a few seconds of slack either side).
func quoteInTranscript(raw json.RawMessage, q string, start, end float64) bool {
	var segs []struct {
		Start *float64 `json:"start"`
		End   *float64 `json:"end"`
		Text  string   `json:"text"`
	}
	if json.Unmarshal(raw, &segs) != nil {
		return false
	}
	var b strings.Builder
	for _, sg := range segs {
		if sg.Start != nil && *sg.Start > end+5 {
			continue
		}
		if sg.End != nil && *sg.End < start-5 {
			continue
		}
		b.WriteString(sg.Text)
		b.WriteByte(' ')
	}
	want := normWords(q)
	return want != "" && strings.Contains(" "+normWords(b.String())+" ", " "+want+" ")
}

// createShare: POST /api/shares. Nothing about the person is stored.
func (s *Server) createShare(w http.ResponseWriter, r *http.Request, user int64) error {
	var in shareInput
	if err := readJSON(r, &in); err != nil {
		return err
	}
	sh, pub, err := s.shareFromInput(user, in)
	if err != nil {
		return err
	}
	sh, err = s.Store.CreateShare(sh)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, s.shareLinks(r, sh, pub))
	return nil
}

type shareLinksJSON struct {
	ID     string            `json:"id"`
	URL    string            `json:"url"`
	Images map[string]string `json:"images"` // og | square | story
}

func (s *Server) shareLinks(r *http.Request, sh store.Share, pub store.SharePublic) shareLinksJSON {
	base := s.publicOrigin(r)
	out := shareLinksJSON{ID: sh.ID, URL: base + "/s/" + sh.ID, Images: map[string]string{}}
	for _, f := range []string{ShareOG, ShareSquare, ShareStory} {
		out.Images[f] = base + shareImagePath(sh, pub, f, sh.Theme == "dark")
	}
	return out
}

// publicOrigin is the address share links use: the configured origin, else
// the request's.
func (s *Server) publicOrigin(r *http.Request) string {
	if s.Origin != "" {
		return strings.TrimRight(s.Origin, "/")
	}
	scheme := "https"
	if r.TLS == nil && (strings.HasPrefix(r.Host, "localhost") || strings.HasPrefix(r.Host, "127.0.0.1")) {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

var shareSuffix = map[string]string{ShareOG: "", ShareSquare: "-sq", ShareStory: "-story"}

// shareImagePath is the versioned, immutable image URL: the hash covers
// everything the image shows, so a new title or artwork gives a new URL.
func shareImagePath(sh store.Share, pub store.SharePublic, format string, dark bool) string {
	p := "/og/" + sh.ID + shareSuffix[format] + "." + shareHash(sh, pub) + ".png"
	if dark {
		p += "?theme=dark"
	}
	return p
}

func shareHash(sh store.Share, pub store.SharePublic) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%v|%v|%s|%s|%s|%s|%s|%s|%v|%d|%v", shareRenderVersion, sh.ID, sh.Kind, sh.Start, sh.End, sh.Quote, sh.Speaker,
		pub.ShowTitle, pub.EpisodeTitle, pub.ShowImage, pub.EpisodeImage, pub.Duration, pub.PublishedAt, pub.Gone)
	return hex.EncodeToString(h.Sum(nil))[:10]
}

// sharePreview: GET /api/shares/preview.png, the card as it would look,
// with nothing stored (the share sheet shows it before Share is tapped).
func (s *Server) sharePreview(w http.ResponseWriter, r *http.Request, user int64) error {
	q := r.URL.Query()
	num := func(k string) float64 { f, _ := strconv.ParseFloat(q.Get(k), 64); return f }
	id := func(k string) int64 { n, _ := strconv.ParseInt(q.Get(k), 10, 64); return n }
	in := shareInput{Kind: q.Get("kind"), EpisodeID: id("episode_id"), ShowID: id("show_id"), Start: num("start"), End: num("end"),
		Quote: q.Get("quote"), Speaker: q.Get("speaker"), Theme: q.Get("theme")}
	sh, pub, err := s.shareFromInput(user, in)
	if err != nil {
		return err
	}
	format := q.Get("format")
	if _, ok := shareSuffix[format]; !ok {
		format = ShareOG
	}
	png, err := s.renderShare(r, sh, pub, format, sh.Theme == "dark")
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Write(png)
	return nil
}

// revokeShare: DELETE /api/admin/shares/{id}. The page then answers 410.
func (s *Server) revokeShare(w http.ResponseWriter, r *http.Request, user int64) error {
	if err := s.Store.RevokeShare(r.PathValue("id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ShareJSON: GET /api/shares/{id}, public. What an app needs to open the
// item: the feed's identifiers (for any server) and this server's ids.
func (s *Server) ShareJSON(w http.ResponseWriter, r *http.Request) {
	sh, pub, status := s.loadShare(r.PathValue("id"))
	if status != http.StatusOK {
		writeError(w, status, http.StatusText(status))
		return
	}
	out := map[string]any{
		"id": sh.ID, "kind": sh.Kind, "theme": sh.Theme, "url": s.publicOrigin(r) + "/s/" + sh.ID,
		"show": map[string]any{"id": sh.ShowID, "title": pub.ShowTitle, "author": pub.ShowAuthor, "podcast_guid": pub.PodcastGUID, "feed_url": pub.FeedURL},
	}
	if sh.EpisodeID != 0 {
		out["episode"] = map[string]any{"id": sh.EpisodeID, "guid": pub.EpisodeGUID, "title": pub.EpisodeTitle, "duration": pub.Duration,
			"published_at": pub.PublishedAt, "gone": pub.Gone}
	}
	if sh.Kind != "episode" && sh.Kind != "show" {
		out["start"] = sh.Start
	}
	if sh.Kind == "clip" || sh.Kind == "quote" {
		out["end"] = sh.End
	}
	if sh.Kind == "quote" {
		out["quote"] = sh.Quote
		if sh.Speaker != "" {
			out["speaker"] = sh.Speaker
		}
	}
	// Not writeJSON: it sets no-store, and this answer is public and the
	// same for everyone.
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(out)
}

// loadShare returns a share and its public data, or the status to answer:
// 404 unknown, 410 revoked (or its feed went private).
func (s *Server) loadShare(id string) (store.Share, store.SharePublic, int) {
	if len(id) != 8 {
		return store.Share{}, store.SharePublic{}, http.StatusNotFound
	}
	sh, err := s.Store.GetShare(id)
	if err != nil {
		return sh, store.SharePublic{}, http.StatusNotFound
	}
	if sh.RevokedAt != 0 {
		return sh, store.SharePublic{}, http.StatusGone
	}
	pub, err := s.Store.ShareSource(sh.ShowID, sh.EpisodeID)
	switch {
	case errors.Is(err, store.ErrPrivateFeed):
		return sh, pub, http.StatusGone
	case err != nil:
		return sh, pub, http.StatusNotFound
	}
	return sh, pub, http.StatusOK
}

// ---------------------------------------------------------------- images

var ogName = regexp.MustCompile(`^([0-9A-Za-z]{8})(-sq|-story)?(?:\.([0-9a-f]{10}))?\.png$`)

// ShareImage: GET /og/{file}, public. A versioned URL is immutable for a
// year; an unversioned one is cached for five minutes.
func (s *Server) ShareImage(w http.ResponseWriter, r *http.Request) {
	m := ogName.FindStringSubmatch(r.PathValue("file"))
	if m == nil {
		http.NotFound(w, r)
		return
	}
	sh, pub, status := s.loadShare(m[1])
	if status != http.StatusOK {
		http.Error(w, http.StatusText(status), status)
		return
	}
	format := map[string]string{"": ShareOG, "-sq": ShareSquare, "-story": ShareStory}[m[2]]
	dark := r.URL.Query().Get("theme") == "dark"
	if m[3] != "" && m[3] != shareHash(sh, pub) {
		// An old version: send them to the current one.
		w.Header().Set("Cache-Control", "public, max-age=300")
		http.Redirect(w, r, shareImagePath(sh, pub, format, dark), http.StatusFound)
		return
	}
	png, err := s.renderShare(r, sh, pub, format, dark)
	if err != nil {
		http.Error(w, "could not draw the card", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	if m[3] != "" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=86400")
	}
	w.Write(png)
}

// A few recent images, so a link posted somewhere busy is drawn once.
var shareImages = struct {
	sync.Mutex
	m    map[string][]byte
	keys []string
}{m: map[string][]byte{}}

func (s *Server) renderShare(r *http.Request, sh store.Share, pub store.SharePublic, format string, dark bool) ([]byte, error) {
	if s.RenderShareCard == nil {
		return nil, errors.New("share cards are not available")
	}
	key := ""
	if sh.ID != "" {
		key = sh.ID + "|" + shareHash(sh, pub) + "|" + format + "|" + strconv.FormatBool(dark)
		shareImages.Lock()
		b, ok := shareImages.m[key]
		shareImages.Unlock()
		if ok {
			return b, nil
		}
	}
	card := s.shareCard(r, sh, pub)
	b, err := s.RenderShareCard(card, format, dark)
	if err != nil || key == "" {
		return b, err
	}
	shareImages.Lock()
	if _, ok := shareImages.m[key]; !ok {
		shareImages.m[key] = b
		shareImages.keys = append(shareImages.keys, key)
		if len(shareImages.keys) > 48 {
			delete(shareImages.m, shareImages.keys[0])
			shareImages.keys = shareImages.keys[1:]
		}
	}
	shareImages.Unlock()
	return b, nil
}

// shareCard builds the card from public data only.
func (s *Server) shareCard(r *http.Request, sh store.Share, pub store.SharePublic) ShareCard {
	c := ShareCard{Kind: sh.Kind, Show: pub.ShowTitle, Duration: pub.Duration, Start: sh.Start, End: sh.End, Quote: sh.Quote, Speaker: sh.Speaker}
	img := pub.EpisodeImage
	if sh.Kind == "show" {
		img = pub.ShowImage
		c.Title = pub.ShowTitle
		c.Show = pub.ShowAuthor
		c.Meta = showMeta(pub)
		c.Alt = pub.ShowTitle + ", a podcast"
	} else {
		c.Title = pub.EpisodeTitle
		c.Meta = episodeMeta(pub)
		if sh.Kind == "moment" || sh.Kind == "clip" {
			if chs, err := s.Store.FeedChapters(sh.EpisodeID); err == nil {
				for _, ch := range chs {
					if ch.Start <= sh.Start+0.5 && (ch.End == 0 || sh.Start < ch.End) {
						c.Meta = "In chapter: " + ch.Title
						if pub.Duration > 0 {
							c.Meta += " · " + length(pub.Duration)
						}
					}
				}
			}
		}
		c.Alt = pub.EpisodeTitle + ", from " + pub.ShowTitle
		switch sh.Kind {
		case "moment":
			c.Alt += ", from " + clock(sh.Start)
		case "clip":
			c.Alt += ", a clip from " + clock(sh.Start) + " to " + clock(sh.End)
		case "quote":
			c.Attrib = pub.ShowTitle + " · " + pub.EpisodeTitle + " · " + clock(sh.Start)
			c.Alt = "“" + sh.Quote + "”, " + c.Attrib
		}
		if a, err := s.Store.EpisodeAnalysis(sh.EpisodeID); err == nil {
			var d struct {
				Peaks []float64 `json:"peaks"`
			}
			if json.Unmarshal(a.Data, &d) == nil {
				c.Peaks = d.Peaks
			}
		}
	}
	if s.ArtFile != nil && img != "" {
		if p, err := s.ArtFile(r.Context(), img, 600); err == nil {
			c.ArtPath = p
		}
	}
	return c
}

func showMeta(pub store.SharePublic) string {
	if pub.ShowAuthor != "" {
		return pub.ShowAuthor
	}
	return ""
}

func episodeMeta(pub store.SharePublic) string {
	parts := []string{}
	if pub.Duration > 0 {
		parts = append(parts, length(pub.Duration))
	}
	if pub.PublishedAt > 0 {
		parts = append(parts, time.UnixMilli(pub.PublishedAt).UTC().Format("2 Jan 2006"))
	}
	return strings.Join(parts, " · ")
}

// length: "1 h 31 m", "38 m".
func length(sec float64) string {
	m := int(sec+30) / 60
	if m >= 60 {
		return fmt.Sprintf("%d h %d m", m/60, m%60)
	}
	return fmt.Sprintf("%d m", max(m, 1))
}

// clock: "6:17", "1:31:34".
func clock(sec float64) string {
	t := int(sec)
	if t >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", t/3600, t/60%60, t%60)
	}
	return fmt.Sprintf("%d:%02d", t/60, t%60)
}
