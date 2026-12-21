// SPDX-License-Identifier: AGPL-3.0-or-later

package poller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/feed"
	"phon/internal/podping"
	"phon/internal/store"
)

func rss(items ...string) string {
	return `<?xml version="1.0"?><rss version="2.0" xmlns:podcast="https://podcastindex.org/namespace/1.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
<channel><title>Test Show</title><itunes:author>Someone</itunes:author><podcast:podping usesPodping="true"/>
<podcast:person role="host" img="https://img.example/h.jpg">Hosty McHost</podcast:person>` + strings.Join(items, "") + `</channel></rss>`
}

func item(guid string, at time.Time, extra string) string {
	return fmt.Sprintf(`<item><guid>%s</guid><title>Episode %s</title><pubDate>%s</pubDate>
<enclosure url="https://cdn.example/%s.mp3?token=SECRET" type="audio/mpeg" length="1000"/><itunes:duration>1:00:00</itunes:duration>%s</item>`,
		guid, guid, at.Format(time.RFC1123Z), guid, extra)
}

func TestPollerEndToEnd(t *testing.T) {
	now := time.Now()
	var body atomic.Value
	var hits atomic.Int32
	status := atomic.Int32{}
	status.Store(200)
	body.Store(rss(item("1", now.Add(-48*time.Hour), ""), item("2", now.Add(-time.Hour), `<podcast:person role="guest">Ada Lovelace</podcast:person>
<podcast:soundbite startTime="10" duration="30">Clip</podcast:soundbite>
<podcast:alternateEnclosure type="audio/mpeg" title="Ad-free" bitrate="128000"><podcast:source uri="https://cdn.example/2-clean.mp3?token=SECRET"/></podcast:alternateEnclosure>`)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if c := int(status.Load()); c != 200 {
			w.WriteHeader(c)
			return
		}
		io.WriteString(w, body.Load().(string))
	}))
	defer srv.Close()

	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	user, _ := st.CreateUser("u", false)
	var logs bytes.Buffer
	var changed atomic.Int32
	p := &Poller{Store: st, Fetcher: &feed.Fetcher{}, Log: slog.New(slog.NewTextHandler(&logs, nil)),
		Changed: func(...int64) { changed.Add(1) }}

	feedURL := srv.URL + "/feed?token=SECRET"
	added, skipped, err := p.ImportOPML(user, []feed.Outline{{Title: "Test", FeedURL: feedURL}, {Title: "Broken", FeedURL: "nope"}})
	if err != nil || added != 1 || len(skipped) != 1 {
		t.Fatalf("import: %d %v %v", added, skipped, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.Run(ctx); close(done) }()
	waitFor(t, func() bool { in, _ := st.Inbox(user); return len(in) == 1 })
	in, _ := st.Inbox(user)
	if in[0].Title != "Episode 2" || in[0].ShowTitle != "Test Show" {
		t.Fatalf("inbox: %+v", in[0])
	}
	// the ad-free alternate was chosen
	if a, err := st.EpisodeAudio(in[0].ID); err != nil || !strings.Contains(a.URL, "2-clean.mp3") {
		t.Fatalf("enclosure choice: %+v %v", a, err)
	}
	// people: the item's own persons, and the show's for an item without any
	if eps, _ := st.PersonEpisodes(user, "ada lovelace", 10); len(eps) != 1 {
		t.Fatalf("guest episodes: %d", len(eps))
	}
	if eps, _ := st.PersonEpisodes(user, "Hosty McHost", 10); len(eps) != 1 || eps[0].Title != "Episode 1" {
		t.Fatalf("host episodes: %+v", eps)
	}

	// a Podping announcement would trigger a fetch, were this feed public; it is private, so nothing matches
	before := hits.Load()
	p.Podping(podping.Event{URL: feedURL, Reason: "update"})
	time.Sleep(100 * time.Millisecond)
	if hits.Load() != before {
		t.Fatal("a private feed was matched to a Podping announcement")
	}
	// a new episode arrives; FetchNow picks it up
	body.Store(rss(item("3", now, ""), item("2", now.Add(-time.Hour), ""), item("1", now.Add(-48*time.Hour), "")))
	sf, _ := st.DueShows(10)
	if len(sf) != 0 {
		t.Fatalf("show still due after a fetch: %+v", len(sf))
	}
	lib, _ := st.Library(user)
	p.FetchNow(lib[0].ID)
	waitFor(t, func() bool { in, _ := st.Inbox(user); return len(in) == 2 })
	if changed.Load() < 2 {
		t.Fatalf("change notifications: %d", changed.Load())
	}
	// failure: recorded with backoff, and nothing secret in logs or the stored error
	status.Store(500)
	if err := p.FetchShow(ctx, lib[0].ID); err == nil {
		t.Fatal("a 500 was not an error")
	}
	health, _ := st.FeedHealthList()
	if health[0].FailCount != 1 || health[0].NextFetchAt < now.Add(10*time.Minute).UnixMilli() {
		t.Fatalf("health after failure: %+v", health[0])
	}
	cancel()
	<-done
	if strings.Contains(logs.String(), "SECRET") || strings.Contains(health[0].LastError, "SECRET") {
		t.Fatalf("token leaked: %s / %s", logs.String(), health[0].LastError)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestIntervalAndEnclosure(t *testing.T) {
	now := time.Now()
	f := func(age time.Duration, podping, complete bool) time.Duration {
		return Interval(&feed.Feed{UsesPodping: podping, Complete: complete, Items: []feed.Item{{Published: now.Add(-age)}}}, now)
	}
	if d := f(3*24*time.Hour, false, false); d != 20*time.Minute {
		t.Errorf("active show: %v", d)
	}
	if d := f(3*24*time.Hour, true, false); d != 3*time.Hour {
		t.Errorf("podping show: %v", d)
	}
	if d := f(2*365*24*time.Hour, false, false); d != 24*time.Hour {
		t.Errorf("dormant show: %v", d)
	}
	if d := f(time.Hour, false, true); d != 7*24*time.Hour {
		t.Errorf("complete show: %v", d)
	}
	// Dormant: 90 days, or four usual gaps when longer.
	series := func(newest time.Duration, gapDays int) *feed.Feed {
		var its []feed.Item
		for i := 0; i < 6; i++ {
			its = append(its, feed.Item{Published: now.Add(-newest - time.Duration(i*gapDays)*24*time.Hour)})
		}
		return &feed.Feed{Items: its}
	}
	if d := Interval(series(100*24*time.Hour, 7), now); d != 24*time.Hour {
		t.Errorf("weekly show quiet for 100 days: %v", d)
	}
	if d := Interval(series(70*24*time.Hour, 7), now); d != 4*time.Hour {
		t.Errorf("weekly show quiet for 70 days is not dormant yet: %v", d)
	}
	if d := Interval(series(100*24*time.Hour, 30), now); d != 4*time.Hour {
		t.Errorf("monthly show quiet for 100 days (< 4 gaps): %v", d)
	}
	video := &feed.Item{Enclosure: &feed.Enclosure{URL: "https://v.example/a.mp4", Type: "video/mp4"},
		AlternateEnclosures: []feed.AlternateEnclosure{
			{Type: "audio/mpeg", Bitrate: 64000, Sources: []feed.Source{{URI: "https://v.example/lo.mp3"}}},
			{Type: "audio/mpeg", Bitrate: 128000, Sources: []feed.Source{{URI: "ipfs://x"}, {URI: "https://v.example/hi.mp3"}}},
		}}
	if e := BestEnclosure(video); e.URL != "https://v.example/hi.mp3" {
		t.Errorf("video-first feed: %+v", e)
	}
	if e := BestEnclosure(&feed.Item{Enclosure: &feed.Enclosure{URL: "https://v.example/a.mp4", Type: "video/mp4"}}); e.URL != "https://v.example/a.mp4" {
		t.Errorf("video only: the video itself (its sound is kept): %+v", e)
	}
	if e := BestEnclosure(&feed.Item{Enclosure: &feed.Enclosure{URL: "https://a.example/a.mp3"}}); e.URL == "" {
		t.Error("an untyped enclosure was dropped")
	}
	if backoff(1) != 15*time.Minute || backoff(20) != 24*time.Hour {
		t.Error("backoff")
	}
}

func TestConvertDuplicateGUIDs(t *testing.T) {
	item := func(n int) feed.Item {
		return feed.Item{GUID: "https://show.example/", Title: fmt.Sprint("E", n),
			Enclosure: &feed.Enclosure{URL: fmt.Sprintf("https://cdn.example/%d.mp3?token=x", n), Type: "audio/mpeg"}}
	}
	f := &feed.Feed{Items: []feed.Item{item(3), item(2), item(1), item(1)}}
	u := Convert(f, "https://show.example/feed", false)
	if len(u.Episodes) != 3 {
		t.Fatalf("%d episodes, want 3", len(u.Episodes))
	}
	seen := map[string]bool{}
	for _, e := range u.Episodes {
		if seen[e.GUID] {
			t.Fatalf("duplicate guid %q", e.GUID)
		}
		seen[e.GUID] = true
		if strings.Contains(e.GUID, "token") || strings.Contains(fmt.Sprint(e.Meta), "token") {
			t.Fatalf("token in clear: %q", e.GUID)
		}
	}
	if u.Episodes[0].GUID != "https://show.example/" {
		t.Fatalf("first item keeps its guid: %q", u.Episodes[0].GUID)
	}
}

func TestNotModifiedThroughRedirectMoves(t *testing.T) {
	var moved atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/old" && moved.Load():
			http.Redirect(w, r, "/new", http.StatusMovedPermanently)
		case r.URL.Path == "/new":
			w.WriteHeader(http.StatusNotModified)
		default:
			w.Header().Set("ETag", `"v1"`)
			io.WriteString(w, rss(item("1", time.Now(), "")))
		}
	}))
	defer srv.Close()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	p := &Poller{Store: st, Fetcher: &feed.Fetcher{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	id, _, _ := st.EnsureShow(srv.URL + "/old")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(p.FetchShow(context.Background(), id))
	moved.Store(true)
	must(p.FetchShow(context.Background(), id))
	sf, err := st.ShowForFetch(id)
	if err != nil || sf.URL != srv.URL+"/new" {
		t.Fatalf("after a 304 through a permanent redirect: %q %v", sf.URL, err)
	}
}
