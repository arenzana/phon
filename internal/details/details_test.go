// SPDX-License-Identifier: AGPL-3.0-or-later

package details

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phon/internal/feed"
	"phon/internal/jobs"
	"phon/internal/store"
)

type env struct {
	skew atomic.Int64 // added to the store clock
	t    *testing.T
	st   *store.Store
	m    *Manager
	srv  *httptest.Server
	logs *bytes.Buffer
	user int64
	show int64
	hits map[string]*atomic.Int32
	n    int
}

const chaptersJSON = `{"version":"1.2.0","chapters":[
 {"startTime":0,"title":"Intro"},
 {"startTime":60,"title":"Sponsor: Acme","img":"https://img.example/a.png","url":"https://acme.example/"},
 {"startTime":90,"title":"silent marker","toc":false},
 {"startTime":120,"title":"The intro of jazz"},
 {"startTime":300,"endTime":320,"title":"Publicidad"},
 {"startTime":400,"title":"Credits"}]}`

const vtt = "WEBVTT\n\n00:00:01.000 --> 00:00:04.000\n<v Ana>Hola a todos.\n\n00:00:04.000 --> 00:00:06.000\n<v Luis>Hola.\n"

const srt = "1\n00:00:01,000 --> 00:00:04,000\nHello from the SRT.\n"

func wordJSON() string {
	// two speakers, word-level, 0.4 s per word
	words := strings.Fields("Welcome back to the show. Today we talk about feeds , parsers and time. " + strings.Repeat("word ", 70))
	var segs []string
	for i, w := range words {
		sp := "Ana"
		if i >= 14 && i < 20 {
			sp = "Luis"
		}
		segs = append(segs, fmt.Sprintf(`{"speaker":%q,"startTime":%.1f,"endTime":%.1f,"body":%q}`, sp, float64(i)*0.4, float64(i)*0.4+0.3, w))
	}
	return `{"version":"1.0.0","segments":[` + strings.Join(segs, ",") + `]}`
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, logs: &bytes.Buffer{}, hits: map[string]*atomic.Int32{}}
	for _, p := range []string{"/chapters.json", "/t.vtt", "/t.srt", "/words.json", "/t.html", "/api/v1/statuses/1234/context"} {
		e.hits[p] = &atomic.Int32{}
	}
	e.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := e.hits[r.URL.Path]; h != nil {
			h.Add(1)
		}
		switch r.URL.Path {
		case "/chapters.json":
			w.Write([]byte(chaptersJSON))
		case "/t.vtt":
			w.Write([]byte(vtt))
		case "/t.srt":
			w.Write([]byte(srt))
		case "/words.json":
			w.Write([]byte(wordJSON()))
		case "/t.html":
			w.Write([]byte("<html><body><p>Just some text.</p></body></html>"))
		case "/big.json":
			w.Write(bytes.Repeat([]byte(" "), maxChapterBytes+10))
		case "/flaky":
			http.Error(w, "busy", http.StatusServiceUnavailable)
		case "/api/v1/statuses/1234/context":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(contextJSON))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(e.srv.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e.st = st
	// The clock moves through an atomic offset: the job runner reads it
	// from its own goroutine.
	st.Now = func() time.Time { return time.Now().Add(time.Duration(e.skew.Load())) }
	e.user, _ = st.CreateUser("u", false)
	e.show, _, _ = st.EnsureShow(e.srv.URL + "/feed")
	st.Subscribe(e.user, e.show, true)
	log := slog.New(slog.NewTextHandler(e.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	runner := jobs.New(st, log)
	runner.Idle = 50 * time.Millisecond
	e.m = &Manager{Store: st, Jobs: runner, Client: http.DefaultClient, Log: log}
	e.m.Register()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go runner.Run(ctx)
	return e
}

// episode adds an episode of 600 s with the given item metadata and notes.
func (e *env) episode(it feed.Item, notes string) int64 {
	e.t.Helper()
	e.n++
	res, err := e.st.ApplyFetch(e.show, store.ShowUpdate{Title: "S", Language: "es-ES", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: fmt.Sprint("g", e.n), Title: "Ep", Description: notes, PublishedAt: time.Now().Add(time.Duration(e.n) * time.Second), Duration: 600, Meta: it},
	}})
	if err != nil || len(res.NewEpisodes) != 1 {
		e.t.Fatalf("add episode: %v %+v", err, res)
	}
	return res.NewEpisodes[0]
}

// settle waits until no job is queued or running.
func (e *env) settle() {
	e.t.Helper()
	for i := 0; i < 400; i++ {
		_, js, err := e.st.JobOverview(200)
		if err != nil {
			e.t.Fatal(err)
		}
		busy := false
		for _, j := range js {
			if j.Status != "done" && j.Status != "failed" {
				busy = true
			}
		}
		if !busy {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	e.t.Fatalf("jobs did not settle; logs:\n%s", e.logs.String())
}

// jobCount is how many jobs were ever queued.
func (e *env) jobCount() int {
	e.t.Helper()
	counts, _, err := e.st.JobOverview(1)
	if err != nil {
		e.t.Fatal(err)
	}
	n := 0
	for _, c := range counts {
		n += c.Count
	}
	return n
}

func (e *env) chapters(ep int64) []store.Chapter {
	e.t.Helper()
	cs, err := e.st.Chapters(e.user, ep)
	if err != nil {
		e.t.Fatal(err)
	}
	return cs
}

func brief(cs []store.Chapter) string {
	var b []string
	for _, c := range cs {
		b = append(b, fmt.Sprintf("%s/%s/%s/%g-%g", c.Source, c.Kind, c.Title, c.Start, c.End))
	}
	return strings.Join(b, " | ")
}

const notes = `<p>Thanks for listening!</p><ul><li>00:00 Welcome</li><li>05:00 A word from our friends</li><li>07:30 Main topic</li><li>09:00 Wrap up</li></ul>`

func TestChapters(t *testing.T) {
	e := newEnv(t)
	inline := []feed.Chapter{{Start: 0, Title: "Cold open"}, {Start: 30, Title: "News"}, {Start: 500, Title: "Outro"}}

	ext := e.episode(feed.Item{Chapters: &feed.ChaptersRef{URL: e.srv.URL + "/chapters.json?token=SECRET"}, InlineChapters: inline}, notes)
	psc := e.episode(feed.Item{InlineChapters: inline}, notes)
	fromNotes := e.episode(feed.Item{}, notes)
	none := e.episode(feed.Item{}, "<p>No timestamps here.</p>")
	gone := e.episode(feed.Item{Chapters: &feed.ChaptersRef{URL: e.srv.URL + "/missing.json?token=SECRET"}, InlineChapters: inline}, "")
	big := e.episode(feed.Item{Chapters: &feed.ChaptersRef{URL: e.srv.URL + "/big.json?token=SECRET"}}, notes)
	all := []int64{ext, psc, fromNotes, none, gone, big}
	// chapters other jobs own must survive
	if err := e.st.ReplaceChapters(ext, "detected", []store.NewChapter{{Kind: "ad", Title: "Detected ad", Start: 200, End: 230}}); err != nil {
		t.Fatal(err)
	}
	for _, id := range all {
		e.m.Ensure(id)
	}
	e.settle()

	want := "feed/intro/Intro/0-60 | feed/sponsor/Sponsor: Acme/60-120 | feed/content/The intro of jazz/120-300 | " +
		"detected/ad/Detected ad/200-230 | feed/sponsor/Publicidad/300-320 | feed/outro/Credits/400-600"
	got := e.chapters(ext)
	if brief(got) != want {
		t.Fatalf("external chapters:\n got %s\nwant %s", brief(got), want)
	}
	if got[1].ImageURL != "https://img.example/a.png" || got[1].URL != "https://acme.example/" || !got[1].Skip {
		t.Fatalf("sponsor chapter: %+v", got[1])
	}
	if got := brief(e.chapters(psc)); got != "feed/intro/Cold open/0-30 | feed/content/News/30-500 | feed/outro/Outro/500-600" {
		t.Fatalf("inline chapters: %s", got)
	}
	if got := brief(e.chapters(fromNotes)); got != "notes/intro/Welcome/0-300 | notes/sponsor/A word from our friends/300-450 | notes/content/Main topic/450-540 | notes/outro/Wrap up/540-600" {
		t.Fatalf("notes chapters: %s", got)
	}
	if got := e.chapters(none); len(got) != 0 {
		t.Fatalf("chapters from nothing: %s", brief(got))
	}
	// a missing file falls back to the inline chapters, an oversized one to the notes
	if got := e.chapters(gone); len(got) != 3 || got[0].Source != "feed" {
		t.Fatalf("fallback after 404: %s", brief(got))
	}
	if got := e.chapters(big); len(got) != 4 || got[0].Source != "notes" {
		t.Fatalf("fallback after oversized file: %s", brief(got))
	}

	// done work is not repeated, and ids (with users' choices) are kept
	before := e.chapters(ext)
	hits := e.hits["/chapters.json"].Load()
	for i := 0; i < 3; i++ {
		for _, id := range all {
			e.m.Ensure(id)
		}
	}
	e.settle()
	if n := e.hits["/chapters.json"].Load(); n != hits || hits != 1 {
		t.Fatalf("chapters fetched %d times, then %d", hits, n)
	}
	if n := e.jobCount(); n != 2*len(all) {
		t.Fatalf("%d jobs for %d episodes", n, len(all))
	}
	// a day later the episode with nothing is looked at again, the done one is not;
	// a rerun over unchanged chapters keeps their ids
	e.skew.Store(int64(25 * time.Hour))
	e.m.Ensure(none)
	e.m.Ensure(ext)
	e.settle()
	// (three more: both jobs of the empty episode, and the transcript job of
	// the other one, which has chapters but no transcript)
	if n := e.jobCount(); n != 2*len(all)+3 {
		t.Fatalf("after a day: %d jobs", n)
	}
	_, js, _ := e.st.JobOverview(200)
	if err := e.m.runChapters(context.Background(), json.RawMessage(fmt.Sprintf(`{"episode":%d}`, ext))); err != nil {
		t.Fatal(err)
	}
	after := e.chapters(ext)
	for i := range before {
		if before[i].ID != after[i].ID {
			t.Fatalf("unchanged chapters were replaced: %d -> %d", before[i].ID, after[i].ID)
		}
	}

	// no token anywhere it could be read
	failed := 0
	for _, j := range js {
		if j.Status == "failed" {
			failed++
			if !strings.Contains(j.LastError, "127.0.0.1") {
				t.Fatalf("error does not name the host: %q", j.LastError)
			}
		}
		if strings.Contains(j.LastError, "SECRET") || strings.Contains(j.Payload, "SECRET") || strings.Contains(j.LastError, "token") {
			t.Fatalf("token in job record: %+v", j)
		}
	}
	if failed != 2 {
		t.Fatalf("%d failed jobs, want 2 (missing and oversized files)", failed)
	}
	if strings.Contains(e.logs.String(), "SECRET") {
		t.Fatalf("token in logs:\n%s", e.logs.String())
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		title       string
		first, last bool
		want        string
	}{
		{"Intro", true, false, "intro"},
		{"Introduction & housekeeping", true, false, "intro"},
		{"Intro", false, false, "content"},
		{"Outro", false, true, "outro"},
		{"Outro", false, false, "content"},
		{"Wrap-up", false, true, "outro"},
		{"Sponsored by Acme", false, false, "sponsor"},
		{"Ad break", false, false, "sponsor"},
		{"Ads", false, false, "sponsor"},
		{"Ad #2", false, false, "sponsor"},
		{"This episode is brought to you by Acme", true, false, "sponsor"},
		{"Patrocinador", false, false, "sponsor"},
		{"Advertisement", false, false, "sponsor"},
		{"Why Google Ads changed", false, false, "content"},
		{"Road trip", false, false, "content"},
		{"Adding RSS support", false, false, "content"},
		{"", true, true, "content"},
	} {
		if got := classify(c.title, c.first, c.last); got != c.want {
			t.Errorf("classify(%q, %v, %v) = %s, want %s", c.title, c.first, c.last, got, c.want)
		}
	}
}

func TestBuildEnds(t *testing.T) {
	got := build([]feed.Chapter{{Start: 10, Title: "B", End: 500}, {Start: 0, Title: "A", End: 5}, {Start: 40, Title: "C"}}, 0)
	if len(got) != 3 || got[0].End != 5 || got[1].End != 40 || got[2].End != 0 || got[0].Title != "A" {
		t.Fatalf("ends: %+v", got)
	}
}

func segments(t *testing.T, tr store.Transcript) []feed.Segment {
	t.Helper()
	var segs []feed.Segment
	if err := json.Unmarshal(tr.Segments, &segs); err != nil {
		t.Fatal(err)
	}
	return segs
}

func TestTranscripts(t *testing.T) {
	e := newEnv(t)
	u := func(p string) string { return e.srv.URL + p + "?token=SECRET" }
	// every format offered: VTT wins whatever the order
	many := e.episode(feed.Item{Transcripts: []feed.Transcript{
		{URL: u("/t.html"), Type: "text/html"},
		{URL: u("/words.json"), Type: "application/json"},
		{URL: u("/t.srt"), Type: "application/x-subrip"},
		{URL: u("/t.vtt"), Type: "text/vtt"},
	}}, "")
	// the show is Spanish: the Spanish SRT beats the English VTT
	lang := e.episode(feed.Item{Transcripts: []feed.Transcript{
		{URL: u("/t.vtt"), Type: "text/vtt", Language: "en"},
		{URL: u("/t.srt"), Type: "application/srt", Language: "es"},
	}}, "")
	words := e.episode(feed.Item{Transcripts: []feed.Transcript{{URL: u("/words.json"), Type: "application/json"}}}, "")
	untimed := e.episode(feed.Item{Transcripts: []feed.Transcript{{URL: u("/t.html"), Type: "text/html"}}}, "")
	// the best file is gone: the next one is used
	fallback := e.episode(feed.Item{Transcripts: []feed.Transcript{
		{URL: u("/missing.vtt"), Type: "text/vtt"}, {URL: u("/t.srt"), Type: "application/x-subrip"}}}, "")
	gone := e.episode(feed.Item{Transcripts: []feed.Transcript{{URL: u("/missing.vtt"), Type: "text/vtt"}}}, "")
	nothing := e.episode(feed.Item{}, "")
	all := []int64{many, lang, words, untimed, fallback, gone, nothing}
	for _, id := range all {
		e.m.Ensure(id)
		e.m.Ensure(id)
	}
	e.settle()

	tr, err := e.st.Transcript(many, "")
	if err != nil {
		t.Fatal(err)
	}
	if segs := segments(t, tr); tr.Source != "feed" || tr.Engine != "vtt" || !tr.Timed || tr.Language != "es-ES" ||
		len(segs) != 2 || segs[0].Speaker != "Ana" || segs[1].Text != "Hola." || segs[0].End != 4 {
		t.Fatalf("vtt transcript: %+v %+v", tr, segs)
	}
	if e.hits["/t.html"].Load() != 1 { // only the untimed-only episode fetched it
		t.Fatalf("html fetched %d times", e.hits["/t.html"].Load())
	}
	if tr, err = e.st.Transcript(lang, "feed"); err != nil || tr.Engine != "srt" || tr.Language != "es" {
		t.Fatalf("language preference: %+v %v", tr, err)
	}
	if tr, err = e.st.Transcript(fallback, ""); err != nil || tr.Engine != "srt" || !tr.Timed {
		t.Fatalf("fallback: %+v %v", tr, err)
	}
	if tr, err = e.st.Transcript(untimed, ""); err != nil || tr.Timed || tr.Engine != "html" || !strings.Contains(string(tr.Segments), "Just some text.") {
		t.Fatalf("untimed: %+v %v", tr, err)
	}
	for _, id := range []int64{gone, nothing} {
		if _, err := e.st.Transcript(id, ""); err != store.ErrNotFound {
			t.Fatalf("transcript for %d: %v", id, err)
		}
	}

	// word-level JSON is merged into sentences
	tr, err = e.st.Transcript(words, "")
	if err != nil || tr.Engine != "json" || !tr.Timed {
		t.Fatalf("words: %+v %v", tr, err)
	}
	segs := segments(t, tr)
	if len(segs) < 5 || len(segs) > 12 {
		t.Fatalf("merged into %d segments: %+v", len(segs), segs)
	}
	if segs[0].Text != "Welcome back to the show." || segs[0].Start != 0 || segs[0].End < 1.8 || segs[0].End > 2 || segs[0].Speaker != "Ana" {
		t.Fatalf("first sentence: %+v", segs[0])
	}
	if segs[1].Text != "Today we talk about feeds, parsers and time." {
		t.Fatalf("second sentence: %+v", segs[1])
	}
	if segs[2].Speaker != "Luis" || len(strings.Fields(segs[2].Text)) != 6 || segs[2].Start != 5.6 || segs[3].Speaker != "Ana" || segs[3].Start != 8 {
		t.Fatalf("speaker change: %+v", segs[1:4])
	}
	for _, g := range segs {
		if n := len(strings.Fields(g.Text)); n > mergeMaxWords || g.End-g.Start > mergeMaxSeconds+1 || g.End <= g.Start {
			t.Fatalf("segment too long: %d words, %+v", n, g)
		}
	}

	if n := e.jobCount(); n != 2*len(all) {
		t.Fatalf("%d jobs for %d episodes", n, len(all))
	}
	_, js, _ := e.st.JobOverview(200)
	sawGone := false
	for _, j := range js {
		if strings.Contains(j.LastError, "SECRET") || strings.Contains(j.Payload, "SECRET") {
			t.Fatalf("token in job record: %+v", j)
		}
		if j.Kind == JobTranscript && strings.Contains(j.Payload, fmt.Sprint(`"episode":`, gone)) &&
			(j.Status != "failed" || !strings.Contains(j.LastError, "status 404") || j.Attempts > 1) {
			t.Fatalf("missing transcript should fail for good at once: %+v", j)
		} else if j.Kind == JobTranscript && j.Status == "failed" {
			sawGone = true
		}
	}
	if !sawGone {
		t.Fatal("the missing transcript left no failed job")
	}
	if strings.Contains(e.logs.String(), "SECRET") {
		t.Fatalf("token in logs:\n%s", e.logs.String())
	}
}

func TestTransientFailureIsRetried(t *testing.T) {
	e := newEnv(t)
	ep := e.episode(feed.Item{Chapters: &feed.ChaptersRef{URL: e.srv.URL + "/flaky?token=SECRET"}}, notes)
	err := e.m.runChapters(context.Background(), json.RawMessage(fmt.Sprintf(`{"episode":%d}`, ep)))
	if err == nil || strings.Contains(err.Error(), "SECRET") || !strings.Contains(err.Error(), "status 503") {
		t.Fatalf("err = %v", err)
	}
	if isPermanent(err) || len(e.chapters(ep)) != 0 {
		t.Fatalf("a 503 must be retried before falling back: %v", err)
	}
}

func TestMergeLeavesPhrasesAlone(t *testing.T) {
	in := []feed.Segment{{Start: 0, End: 2, Text: "This is a phrase."}, {Start: 2, End: 4, Text: "And another one here."}}
	if out := mergeWords(in); len(out) != 2 {
		t.Fatalf("merged phrases: %+v", out)
	}
}

func TestRankTranscripts(t *testing.T) {
	got := rankTranscripts([]feed.Transcript{
		{URL: "https://x.example/a.txt"}, {URL: "https://x.example/a.json"}, {URL: ""},
		{URL: "https://x.example/a", Type: "application/srt"}, {URL: "https://x.example/a.vtt", Language: "fr"},
		{URL: "https://x.example/b", Type: "text/vtt; charset=utf-8", Language: "en-GB"},
	}, "en")
	var order []string
	for _, c := range got {
		order = append(order, c.format+c.Language)
	}
	if s := strings.Join(order, ","); s != "vtten-GB,srt,json,text,vttfr" {
		t.Fatalf("order: %s", s)
	}
}

func TestTranscriptHostDown(t *testing.T) {
	e := newEnv(t)
	u := func(p string) string { return e.srv.URL + p + "?token=SECRET" }
	run := func(id int64) error {
		return e.m.runTranscript(context.Background(), json.RawMessage(fmt.Sprintf(`{"episode":%d}`, id)))
	}
	// The preferred file's host is failing; another timed file works: use it.
	timedOther := e.episode(feed.Item{Transcripts: []feed.Transcript{
		{URL: u("/flaky"), Type: "text/vtt"}, {URL: u("/t.srt"), Type: "application/x-subrip"}}}, "")
	if err := run(timedOther); err != nil {
		t.Fatalf("timed fallback: %v", err)
	}
	if tr, err := e.st.Transcript(timedOther, ""); err != nil || tr.Engine != "srt" {
		t.Fatalf("timed fallback: %+v %v", tr, err)
	}
	// Only untimed text besides: retry for the preferred one.
	untimedOther := e.episode(feed.Item{Transcripts: []feed.Transcript{
		{URL: u("/flaky"), Type: "text/vtt"}, {URL: u("/t.html"), Type: "text/html"}}}, "")
	if err := run(untimedOther); err == nil || isPermanent(err) {
		t.Fatalf("untimed fallback must retry: %v", err)
	}
}
