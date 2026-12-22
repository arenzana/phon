// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"phon/internal/store"
)

// The public share page (design canvas SharePage, SharePageView): only what
// the feed publishes, a one-minute preview streamed from the show's own
// file, the feed's chapters, Open in Phon, TestFlight and other apps. No
// cookies, no tracking, no third-party requests except the preview audio
// the visitor plays.

// TestFlightURL is where "Get Phon on TestFlight" leads.
var TestFlightURL = "https://phon.fm/#testflight"

type sharePage struct {
	Nonce, Origin, ID, Kind, Theme   string
	Title, Show, Author, Meta, Pill  string
	Description                      string
	ArtURL, ArtAlt                   string
	OGImage, OGSquare, OGAlt, OGDesc string
	PageURL, OpenURL, OpenLabel      string
	TestFlight                       string
	AudioURL                         string
	PreviewFrom, PreviewTo           float64
	PreviewLabel, FromLabel, ToLabel string
	Wave                             template.HTML
	Quote, Speaker                   string
	Chapters                         []pageChapter
	MoreChapters                     string
	FeedLabel, FeedURL, GUID         string
	Episodes                         string
	Apps                             []pageApp
	Gone, IsShow                     bool
	SerifFont                        string
	RingsWide, RingsPhone            template.HTML
}

type pageChapter struct {
	T, Title string
	Here     bool
}

type pageApp struct {
	Name, URL string
	Copy      bool
}

// SharePage: GET /s/{id}.
func (s *Server) SharePage(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Del("Set-Cookie")
	sh, pub, status := s.loadShare(r.PathValue("id"))
	if status != http.StatusOK {
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "public, max-age=300")
		w.WriteHeader(status)
		msg := "This link doesn't exist."
		if status == http.StatusGone {
			msg = "This link was taken down."
		}
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><title>Phon</title><body style="margin:0;font:17px/1.5 -apple-system,system-ui,sans-serif;background:#FBF9F6;color:#17151A;display:grid;place-items:center;min-height:100vh"><main style="padding:24px;text-align:center"><p style="font-size:22px;font-weight:600;margin:0">%s</p><p style="color:#6B655D">Phon, a free podcast player. <a href="https://phon.fm" style="color:#7D2335">phon.fm</a></p></main>`, msg)
		return
	}
	nonce := make([]byte, 16)
	rand.Read(nonce)
	p := s.sharePageData(r, sh, pub)
	p.Nonce = base64.StdEncoding.EncodeToString(nonce)
	var buf bytes.Buffer
	if err := sharePageTmpl.Execute(&buf, p); err != nil {
		http.Error(w, "could not show this link", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "public, max-age=300, stale-while-revalidate=86400")
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; font-src 'self'; style-src 'unsafe-inline'; media-src https: http:; script-src 'nonce-"+p.Nonce+"'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	w.Write(buf.Bytes())
}

// ShareArt: GET /s/{id}/art.jpg, the cached artwork (never hotlinked).
func (s *Server) ShareArt(w http.ResponseWriter, r *http.Request) {
	sh, pub, status := s.loadShare(r.PathValue("id"))
	if status != http.StatusOK || s.ArtFile == nil {
		http.NotFound(w, r)
		return
	}
	img := pub.EpisodeImage
	if sh.EpisodeID == 0 {
		img = pub.ShowImage
	}
	path, err := s.ArtFile(r.Context(), img, 600)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	b, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(b)
}

func (s *Server) sharePageData(r *http.Request, sh store.Share, pub store.SharePublic) sharePage {
	origin := s.publicOrigin(r)
	dark := sh.Theme == "dark"
	p := sharePage{Origin: origin, ID: sh.ID, Kind: sh.Kind, Theme: sh.Theme, Show: pub.ShowTitle, Author: pub.ShowAuthor,
		PageURL: origin + "/s/" + sh.ID, TestFlight: TestFlightURL, SerifFont: s.SerifFont, Gone: pub.Gone, IsShow: sh.Kind == "show",
		ArtURL: "/s/" + sh.ID + "/art.jpg", GUID: pub.PodcastGUID, FeedURL: pub.FeedURL}
	p.OGImage = origin + shareImagePath(sh, pub, ShareOG, dark)
	p.OGSquare = origin + shareImagePath(sh, pub, ShareSquare, dark)
	card := ShareCard{}
	if sh.Kind == "show" {
		p.Title = pub.ShowTitle
		p.Meta = strings.Trim(pub.ShowAuthor+" · "+cadence(pub.GapDays), " ·")
		p.Description = plainText(pub.ShowDescription, 320)
		p.ArtAlt = pub.ShowTitle + " artwork"
		p.OGDesc = strings.Trim(pub.ShowAuthor+" · "+fmt.Sprint(pub.Episodes)+" episodes", " ·")
		p.OGAlt = pub.ShowTitle + ", a podcast"
		p.OpenURL, p.OpenLabel = "phon://s/"+sh.ID+"?server="+url.QueryEscape(origin), "Open in Phon"
	} else {
		card = s.shareCard(r, sh, pub)
		p.Title = pub.EpisodeTitle
		p.ArtAlt = pub.ShowTitle + " artwork"
		p.OGAlt = card.Alt
		p.Description = plainText(pub.EpisodeDescription, 320)
		chapters, _ := s.Store.FeedChapters(sh.EpisodeID)
		meta := []string{}
		if pub.PublishedAt > 0 {
			meta = append(meta, timeOf(pub.PublishedAt))
		}
		if pub.Duration > 0 {
			meta = append(meta, length(pub.Duration))
		}
		if len(chapters) > 0 {
			meta = append(meta, fmt.Sprintf("%d chapters", len(chapters)))
		}
		p.Meta = strings.Join(meta, " · ")
		p.OGDesc = pub.ShowTitle + " · " + strings.Join(meta[min(1, len(meta)):], " · ")
		from := 0.0
		if sh.Kind != "episode" {
			from = sh.Start
		}
		here := -1
		for i, c := range chapters {
			if c.Start <= from+0.5 && (c.End == 0 || from < c.End) {
				here = i
			}
		}
		switch sh.Kind {
		case "moment":
			p.Pill = "Shared from " + clock(sh.Start)
		case "clip":
			p.Pill = "Clip · " + clock(sh.Start) + " to " + clock(sh.End)
		case "quote":
			p.Pill = "Quote at " + clock(sh.Start)
			p.Quote, p.Speaker = sh.Quote, sh.Speaker
			p.OGDesc = "“" + sh.Quote + "”"
		}
		if here >= 0 && sh.Kind != "episode" {
			p.Pill += " · " + chapters[here].Title
		}
		at := ""
		if sh.Kind != "episode" {
			at = " at " + clock(sh.Start)
		}
		p.OpenURL, p.OpenLabel = "phon://s/"+sh.ID+"?server="+url.QueryEscape(origin), "Open in Phon"+at
		// Up to six chapters around the shared one.
		lo := max(0, min(here-2, len(chapters)-6))
		for i := lo; i < len(chapters) && i < lo+6; i++ {
			p.Chapters = append(p.Chapters, pageChapter{T: clock(chapters[i].Start), Title: chapters[i].Title, Here: i == here && sh.Kind != "episode"})
		}
		if rest := len(chapters) - lo - len(p.Chapters); rest > 0 {
			p.MoreChapters = fmt.Sprintf("and %d more, to %s", rest, clock(pub.Duration))
		}
		// The preview: a minute from the shared moment, from the show's own file.
		if pub.AudioURL != "" && !pub.Gone && strings.HasPrefix(pub.AudioURL, "http") {
			p.AudioURL = pub.AudioURL
			p.PreviewFrom = from
			p.PreviewTo = from + 60
			if sh.Kind == "clip" || sh.Kind == "quote" {
				p.PreviewTo = math.Max(sh.End, from+10)
			}
			if pub.Duration > 0 {
				p.PreviewTo = math.Min(p.PreviewTo, pub.Duration)
			}
			p.FromLabel, p.ToLabel = clock(p.PreviewFrom), clock(p.PreviewTo)
			p.PreviewLabel = "1-minute preview, streamed from the show's own file"
			if sh.Kind == "clip" || sh.Kind == "quote" {
				p.PreviewLabel = "The shared part, streamed from the show's own file"
			}
			p.Wave = waveSVG(card.Peaks, pub.Duration, p.PreviewFrom, p.PreviewTo)
		}
	}
	if u, err := url.Parse(pub.FeedURL); err == nil {
		p.FeedLabel = strings.TrimPrefix(u.Host+u.Path, "www.")
	}
	if pub.Episodes > 0 {
		p.Episodes = fmt.Sprint(pub.Episodes)
		if c := cadence(pub.GapDays); c != "" {
			p.Episodes += " · " + c
		}
	}
	feed := pub.FeedURL
	bare := strings.TrimPrefix(strings.TrimPrefix(feed, "https://"), "http://")
	p.Apps = []pageApp{
		{Name: "Apple Podcasts", URL: "https://podcasts.apple.com/search?term=" + url.QueryEscape(pub.ShowTitle)},
		{Name: "Overcast", URL: "overcast://x-callback-url/add?url=" + url.QueryEscape(feed)},
		{Name: "Pocket Casts", URL: "pktc://subscribe/" + bare},
		{Name: "Podcast Index", URL: "https://podcastindex.org/search?q=" + url.QueryEscape(pub.ShowTitle)},
		{Name: "Copy RSS feed link", URL: feed, Copy: true},
	}
	p.RingsWide = pageRings(1440, 520, 1.3)
	p.RingsPhone = pageRings(390, 300, 0.7)
	return p
}

func timeOf(ms int64) string {
	return time.UnixMilli(ms).UTC().Format("Mon 2 Jan 2006")
}

func cadence(gap float64) string {
	switch {
	case gap <= 0:
		return ""
	case gap < 1.5:
		return "daily"
	case gap < 4:
		return "a few times a week"
	case gap < 10:
		return "weekly"
	case gap < 20:
		return "every two weeks"
	case gap < 45:
		return "monthly"
	}
	return ""
}

var tags = regexp.MustCompile(`(?s)<[^>]*>`)
var spaces = regexp.MustCompile(`\s+`)

// plainText: show notes as plain text, cut at a word near n characters.
func plainText(html string, n int) string {
	t := tags.ReplaceAllString(html, " ")
	t = strings.NewReplacer("&amp;", "&", "&nbsp;", " ", "&#39;", "'", "&quot;", `"`, "&lt;", "<", "&gt;", ">").Replace(t)
	t = strings.TrimSpace(spaces.ReplaceAllString(t, " "))
	r := []rune(t)
	if len(r) <= n {
		return t
	}
	cut := string(r[:n])
	if i := strings.LastIndex(cut, " "); i > n/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}

// pageRings: title ornament B for the page's top-right corner (the board's
// rings(): 16 rings from the corner, the 7th the accent).
func pageRings(W, H int, k float64) template.HTML {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg aria-hidden="true" width="%d" height="%d" viewBox="0 0 %d %d">`, W, H, W, H)
	cx, cy := float64(W)+4, -4.0
	for i := 0; i < 16; i++ {
		r := (80 + 24*float64(i)) * k
		var pts []string
		for a := math.Pi / 2; a <= math.Pi+0.001; a += 0.012 {
			rr := r + 1.6*k*(0.55*math.Sin(a*40+float64(i)*1.7)+0.3*math.Sin(a*97+float64(i)))
			y := cy + rr*math.Sin(a)
			if y <= float64(H) {
				pts = append(pts, fmt.Sprintf("%.1f %.1f", cx+rr*math.Cos(a), y))
			}
		}
		if len(pts) < 2 {
			continue
		}
		cls, w := "r", 0.9
		op := fmt.Sprintf("style=\"--o:%.3f\"", 0.1*(1-float64(i)/20))
		if i == 6 {
			cls, w, op = "a", 1.2, ""
		}
		fmt.Fprintf(&b, `<path class="%s" %s d="M%s" stroke-width="%.1f"/>`, cls, op, strings.Join(pts, "L"), w)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// waveSVG draws the preview's stretch of the episode's waveform: a few
// stacked smooth lines (Waveform A), played part drawn by the player.
func waveSVG(peaks []float64, dur, from, to float64) template.HTML {
	const W, H = 600.0, 40.0
	n := 120
	vals := make([]float64, n)
	for i := range vals {
		t := from + (to-from)*float64(i)/float64(n-1)
		v := 0.35 + 0.25*math.Sin(t/3)*math.Sin(t/11)
		if len(peaks) > 0 && dur > 0 {
			j := int(t / dur * float64(len(peaks)))
			if j >= 0 && j < len(peaks) {
				v = peaks[j]
			}
		}
		vals[i] = math.Max(0.08, math.Min(1, v))
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="wave" viewBox="0 0 %.0f %.0f" preserveAspectRatio="none" aria-hidden="true">`, W, H)
	for line := 0; line < 4; line++ {
		scale := 1 - 0.2*float64(line)
		var pts []string
		for i, v := range vals {
			x := W * float64(i) / float64(n-1)
			y := H/2 - v*scale*(H/2-2)*math.Sin(float64(i)*0.9+float64(line))
			pts = append(pts, fmt.Sprintf("%.1f %.1f", x, y))
		}
		fmt.Fprintf(&b, `<path d="M%s" vector-effect="non-scaling-stroke"/>`, strings.Join(pts, "L"))
	}
	b.WriteString(`<rect class="played" x="0" y="0" width="0" height="40"/></svg>`)
	return template.HTML(b.String())
}

var sharePageTmpl = template.Must(template.New("share").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}}{{if not .IsShow}} · {{.Show}}{{end}}</title>
<meta name="description" content="{{.OGDesc}}">
<link rel="canonical" href="{{.PageURL}}">
<meta property="og:type" content="website">
<meta property="og:site_name" content="Phon">
<meta property="og:url" content="{{.PageURL}}">
<meta property="og:title" content="{{.Title}}">
<meta property="og:description" content="{{.OGDesc}}">
<meta property="og:image" content="{{.OGImage}}">
<meta property="og:image:type" content="image/png">
<meta property="og:image:width" content="1200">
<meta property="og:image:height" content="630">
<meta property="og:image:alt" content="{{.OGAlt}}">
<meta property="og:image" content="{{.OGSquare}}">
<meta property="og:image:type" content="image/png">
<meta property="og:image:width" content="1080">
<meta property="og:image:height" content="1080">
<meta property="og:image:alt" content="{{.OGAlt}}">
<meta name="twitter:card" content="summary_large_image">
<meta name="twitter:title" content="{{.Title}}">
<meta name="twitter:description" content="{{.OGDesc}}">
<meta name="twitter:image" content="{{.OGImage}}">
<meta name="twitter:image:alt" content="{{.OGAlt}}">
<meta name="color-scheme" content="light dark">
<style>
{{if .SerifFont}}@font-face{font-family:Fraunces;font-weight:100 900;font-display:swap;src:url({{.SerifFont}}) format("woff2")}{{end}}
:root{--bg:#FBF9F6;--ink:#17151A;--acc:#7D2335;--sub:#6B655D;--card:#FFFFFF;--cardRing:0 0 0 1px #EFE9E0;--rule:#EFE9E0;--line:rgba(23,21,26,.35);--cta:none;--ctaSm:none;--pill:rgba(125,35,53,.55);--pillFg:#7D2335;--shadow:0 24px 48px -24px rgba(23,21,26,.35);--rOp:1;--aOp:.5;--wPlayed:.5;--wUn:.17}
@media (prefers-color-scheme:dark){:root{--bg:#211E1B;--ink:#FBF9F6;--acc:#FBF9F6;--sub:#A49C92;--card:#2B2824;--cardRing:none;--rule:rgba(251,249,246,.1);--line:rgba(251,249,246,.5);--cta:0 0 0 2px #211E1B,0 0 0 3.5px rgba(251,249,246,.85);--ctaSm:0 0 0 1.5px #2B2824,0 0 0 2.5px rgba(251,249,246,.8);--pill:rgba(251,249,246,.55);--pillFg:#FBF9F6;--shadow:0 24px 48px -20px rgba(0,0,0,.6);--rOp:1.3;--aOp:.45;--wPlayed:.55;--wUn:.2}}
*{box-sizing:border-box}
body{margin:0;background:var(--bg);color:var(--ink);font-family:-apple-system,BlinkMacSystemFont,"SF Pro Text",Inter,system-ui,sans-serif;-webkit-font-smoothing:antialiased;position:relative;overflow-x:hidden}
.serif{font-family:Fraunces,Georgia,serif;font-weight:600}
.rings{position:absolute;right:0;top:0;pointer-events:none}
.rings svg{display:block}.rings .p{display:none}
.rings path{fill:none;stroke-linecap:round}.rings path.r{stroke:var(--ink);stroke-opacity:calc(var(--o)*var(--rOp))}.rings path.a{stroke:var(--acc);stroke-opacity:var(--aOp)}
header{position:relative;display:flex;align-items:center;justify-content:space-between;padding:22px 40px;max-width:1160px;margin:0 auto}
.brand{display:flex;align-items:center;gap:10px;font-size:24px;letter-spacing:-.02em;color:var(--ink);text-decoration:none}
.btn{height:50px;padding:0 24px;border-radius:25px;display:inline-flex;align-items:center;gap:8px;background:#7D2335;color:#FBF9F6;box-shadow:var(--cta);text-decoration:none;font-size:16px;font-weight:700;border:0;font-family:inherit;cursor:pointer}
.btn.sm{height:38px;padding:0 16px;border-radius:19px;font-size:14px}
.btn.ghost{background:transparent;color:var(--ink);box-shadow:inset 0 0 0 1.5px var(--line);font-weight:600}
main{position:relative;max-width:1160px;margin:0 auto;padding:30px 40px 0}
.hero{display:flex;gap:48px;align-items:flex-start}
.art{width:340px;height:340px;border-radius:36px;object-fit:cover;flex-shrink:0;box-shadow:var(--shadow);background:var(--card)}
.info{min-width:0;flex:1}
.show{font-size:18px;font-weight:600;color:var(--sub)}
h1{margin:6px 0 0;font-size:52px;line-height:1.06;letter-spacing:-.02em}
.meta{margin-top:10px;font-size:15px;color:var(--sub)}
.pill{margin-top:16px;display:inline-flex;align-items:center;min-height:34px;padding:6px 14px;border-radius:17px;box-shadow:inset 0 0 0 1.5px var(--pill);color:var(--pillFg);font-size:14px;font-weight:700}
.quote{margin:18px 0 0;font-size:26px;line-height:1.25;letter-spacing:-.01em}
.quote cite{display:block;margin-top:6px;font:700 15px/1.4 -apple-system,system-ui,sans-serif;font-style:normal;color:var(--sub)}
.player{margin-top:20px;padding:16px 18px;border-radius:22px;background:var(--card);box-shadow:var(--cardRing);display:flex;align-items:center;gap:16px}
.play{width:56px;height:56px;border-radius:28px;border:0;flex-shrink:0;background:#7D2335;box-shadow:var(--cta);display:flex;align-items:center;justify-content:center;cursor:pointer}
.wave{display:block;width:100%;height:40px}.wave path{fill:none;stroke:var(--ink);stroke-opacity:var(--wUn);stroke-width:.8}
.wave .played{fill:var(--acc);opacity:.12}
.times{margin-top:4px;display:flex;justify-content:space-between;gap:8px;font-size:12.5px;color:var(--sub);font-variant-numeric:tabular-nums}
.ctas{margin-top:18px;display:flex;flex-wrap:wrap;gap:10px}
.other{margin-top:16px;font-size:13px;font-weight:700;color:var(--sub)}
.apps{margin-top:8px;display:flex;flex-wrap:wrap;gap:8px}
.apps a,.apps button{height:34px;padding:0 14px;border-radius:17px;display:flex;align-items:center;background:var(--card);box-shadow:var(--cardRing);font:600 13.5px -apple-system,system-ui,sans-serif;color:var(--ink);text-decoration:none;border:0;cursor:pointer}
.low{margin-top:44px;display:flex;gap:24px;align-items:flex-start}
.box{min-width:0;width:100%;border-radius:22px;background:var(--card);box-shadow:var(--cardRing)}
.chapters{flex:1.4;padding:6px 20px 10px}
.box h2{margin:14px 0 6px;font-size:13px;font-weight:700;letter-spacing:1px;text-transform:uppercase;color:var(--sub)}
.ch{display:flex;align-items:center;gap:12px;min-height:46px;padding:6px 0;border-top:1px solid var(--rule)}
.ch .t{width:46px;font-size:13px;color:var(--sub);font-variant-numeric:tabular-nums;flex-shrink:0}
.ch .n{flex:1;min-width:0;font-size:15px;font-weight:500;line-height:1.3}.ch.here .n{font-weight:700}
.here-tag{height:24px;padding:0 10px;border-radius:12px;background:#7D2335;color:#FBF9F6;display:flex;align-items:center;font-size:12px;font-weight:700;box-shadow:var(--ctaSm);flex-shrink:0}
.more{padding:10px 0 6px;border-top:1px solid var(--rule);font-size:14px;color:var(--sub)}
aside{flex:1;padding:20px;font-size:14px;line-height:1.55;color:var(--sub)}
aside h2{margin:0 0 8px!important}
aside p{margin:0}
.facts{margin-top:14px;display:grid;grid-template-columns:88px 1fr;gap:6px 10px;font-size:13px}
.facts b{color:var(--ink)}.facts span{word-break:break-all}
.desc{margin-top:14px;color:var(--sub);font-size:15px;line-height:1.5;max-width:640px}
footer{margin-top:28px;padding:18px 0 30px;border-top:1px solid var(--rule);display:flex;flex-wrap:wrap;justify-content:space-between;gap:8px;font-size:13px;color:var(--sub)}
footer a{color:inherit}
@media (max-width:760px){
 .rings .w{display:none}.rings .p{display:block}
 header{padding:10px 20px}main{padding:6px 20px 0}
 .hero{flex-direction:column;gap:20px;align-items:stretch}
 .art{width:180px;height:180px;border-radius:24px}
 .show{font-size:15px}h1{font-size:32px}.quote{font-size:21px}
 .low{margin-top:26px;flex-direction:column}
}
</style>
</head>
<body>
<div class="rings"><div class="w">{{.RingsWide}}</div><div class="p">{{.RingsPhone}}</div></div>
<header>
 <a class="brand serif" href="https://phon.fm"><svg width="30" height="30" viewBox="0 0 100 100" aria-hidden="true"><g fill="none" stroke="currentColor"><circle cx="50" cy="50" r="44" stroke-width="3" opacity=".55"/><circle cx="50" cy="50" r="34" stroke-width="3" opacity=".55"/><circle cx="50" cy="50" r="24" stroke-width="5" style="stroke:var(--acc)"/><circle cx="50" cy="50" r="14" stroke-width="3" opacity=".55"/></g></svg>Phon</a>
 <a class="btn sm" href="{{.OpenURL}}">Open in Phon</a>
</header>
<main>
 <div class="hero">
  <img class="art" src="{{.ArtURL}}" alt="{{.ArtAlt}}" width="340" height="340">
  <div class="info">
   {{if not .IsShow}}<div class="show">{{.Show}}</div>{{end}}
   <h1 class="serif">{{.Title}}</h1>
   {{if .Meta}}<div class="meta">{{.Meta}}</div>{{end}}
   {{if .Gone}}<div class="meta">This episode is no longer in the feed.</div>{{end}}
   {{if .Pill}}<div class="pill">{{.Pill}}</div>{{end}}
   {{if .Quote}}<blockquote class="quote serif">“{{.Quote}}”{{if .Speaker}}<cite>{{.Speaker}}</cite>{{end}}</blockquote>{{end}}
   {{if .AudioURL}}
   <div class="player" aria-label="Preview player">
    <button class="play" id="play" aria-label="Play a preview from {{.FromLabel}}"><svg width="22" height="22" viewBox="0 0 24 24" fill="#FBF9F6" aria-hidden="true"><path id="glyph" d="M8 5.5v13l10.5-6.5z"/></svg></button>
    <div style="min-width:0;flex:1">{{.Wave}}<div class="times"><span>{{.FromLabel}}</span><span>{{.PreviewLabel}}</span><span>{{.ToLabel}}</span></div></div>
    <audio id="audio" preload="none" src="{{.AudioURL}}"></audio>
   </div>
   {{end}}
   {{if .IsShow}}{{if .Description}}<p class="desc">{{.Description}}</p>{{end}}{{end}}
   <div class="ctas">
    <a class="btn" href="{{.OpenURL}}">{{.OpenLabel}}</a>
    <a class="btn ghost" href="{{.TestFlight}}">Get Phon on TestFlight</a>
   </div>
   <div class="other">Or listen in another app</div>
   <div class="apps">{{range .Apps}}{{if .Copy}}<button type="button" id="copy" data-url="{{.URL}}">{{.Name}}</button>{{else}}<a href="{{.URL}}" rel="noopener noreferrer">{{.Name}}</a>{{end}}{{end}}</div>
  </div>
 </div>
 <div class="low">
  {{if .Chapters}}<section class="box chapters" aria-labelledby="ch-h"><h2 id="ch-h">Chapters, from the feed</h2>
   {{range .Chapters}}<div class="ch{{if .Here}} here{{end}}"><span class="t">{{.T}}</span><span class="n">{{.Title}}</span>{{if .Here}}<span class="here-tag">Shared here</span>{{end}}</div>{{end}}
   {{if .MoreChapters}}<div class="more">{{.MoreChapters}}</div>{{end}}
  </section>{{end}}
  <aside class="box">
   <h2>About this link</h2>
   <p>Someone shared this from Phon. The page shows only what {{.Show}} publishes in its public feed. Nothing about the person who shared it, their library or their listening is here.</p>
   <div class="facts">
    {{if .FeedLabel}}<b>Feed</b><span>{{.FeedLabel}}</span>{{end}}
    {{if .GUID}}<b>Podcast GUID</b><span>{{.GUID}}</span>{{end}}
    {{if .Episodes}}<b>Episodes</b><span>{{.Episodes}}</span>{{end}}
   </div>
  </aside>
 </div>
 <footer><span>Phon, a free podcast player for iPhone, iPad, Mac and the web. No account needed to listen.</span><a href="https://phon.fm">phon.fm</a></footer>
</main>
<script nonce="{{.Nonce}}">
(function(){
 var a=document.getElementById('audio'),b=document.getElementById('play'),g=document.getElementById('glyph'),pl=document.querySelector('.wave .played');
 var from={{.PreviewFrom}},to={{.PreviewTo}};
 if(a&&b){
  var PLAY='M8 5.5v13l10.5-6.5z',PAUSE='M7 5h3.5v14H7zM13.5 5H17v14h-3.5z';
  b.addEventListener('click',function(){
   if(a.paused){if(a.currentTime<from||a.currentTime>=to)a.currentTime=from;a.play().catch(function(){});}else a.pause();
  });
  a.addEventListener('loadedmetadata',function(){if(a.currentTime<from)a.currentTime=from;});
  a.addEventListener('play',function(){g.setAttribute('d',PAUSE);b.setAttribute('aria-label','Pause the preview');});
  a.addEventListener('pause',function(){g.setAttribute('d',PLAY);b.setAttribute('aria-label','Play the preview');});
  a.addEventListener('timeupdate',function(){
   if(a.currentTime>=to){a.pause();a.currentTime=from;}
   if(pl)pl.setAttribute('width',String(Math.max(0,Math.min(1,(a.currentTime-from)/(to-from)))*600));
  });
 }
 var c=document.getElementById('copy');
 if(c)c.addEventListener('click',function(){navigator.clipboard&&navigator.clipboard.writeText(c.dataset.url).then(function(){c.textContent='Copied';setTimeout(function(){c.textContent='Copy RSS feed link'},1600)})});
})();
</script>
</body>
</html>
`))
