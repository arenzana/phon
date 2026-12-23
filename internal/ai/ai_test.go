// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"phon/internal/jobs"
	"phon/internal/store"
)

func TestMakeUnits(t *testing.T) {
	segs := []Segment{
		{Start: 0, End: 3, Text: "Hello there."},
		{Start: 3, End: 9, Text: "This is a show about things."},
		{Start: 9, End: 12, Text: "And more"},
		{Start: 12, End: 33, Text: "a very long run without an end"},
		{Start: 33, End: 35, Text: "Bye."},
	}
	us := MakeUnits(segs)
	if len(us) != 3 {
		t.Fatalf("units = %+v", us)
	}
	if us[0].Start != 0 || us[0].End != 9 || us[0].Text != "Hello there. This is a show about things." {
		t.Errorf("unit 0 = %+v", us[0])
	}
	if us[1].Start != 9 || us[1].End != 33 { // closed at 20 s regardless
		t.Errorf("unit 1 = %+v", us[1])
	}
	if got := RenderUnits(us[:1]); got != "[u0 00:00] Hello there. This is a show about things.\n" {
		t.Errorf("render = %q", got)
	}
	if clock(3725) != "1:02:05" {
		t.Error(clock(3725))
	}
}

func TestParseReplies(t *testing.T) {
	us := []Unit{{0, 0, 10, "a", ""}, {1, 10, 19, "b", ""}, {2, 19, 26, "c", ""}, {3, 26, 60, "d", ""}}
	sp, err := ParseSponsors("```json\n{\"sponsors\":[{\"start_unit\":2,\"end_unit\":2,\"brand\":\"Short\"},{\"start_unit\":1,\"end_unit\":1,\"brand\":\"Tag\"},{\"start_unit\":3,\"end_unit\":9}]}\n```", us)
	if err != nil {
		t.Fatal(err)
	}
	// 7 s dropped, 9 s kept (sponsor tags), out-of-range dropped.
	if len(sp) != 1 || sp[0].Brand != "Tag" || sp[0].Start != 10 || sp[0].End != 19 {
		t.Errorf("sponsors = %+v", sp)
	}
	// one stretch returned once per brand (end credits): one span naming them all
	sp, err = ParseSponsors(`{"sponsors":[{"start_unit":1,"end_unit":1,"brand":"Zoc Doc"},{"start_unit":1,"end_unit":1,"brand":"Claude"},{"start_unit":1,"end_unit":1,"brand":"Claude"}]}`, us)
	if err != nil || len(sp) != 1 || sp[0].Brand != "Zoc Doc, Claude" {
		t.Errorf("merged = %+v %v", sp, err)
	}
	ch, err := ParseChapters(`{"chapters":[{"start_unit":2,"title":"Later"},{"start_unit":1,"title":" Intro "},{"start_unit":9,"title":"x"}]}`, []float64{0, 10, 19, 26})
	if err != nil {
		t.Fatal(err)
	}
	if len(ch) != 2 || ch[0].Start != 0 || ch[0].Title != "Intro" || ch[1].Start != 19 {
		t.Errorf("chapters = %+v", ch)
	}
	if _, err := ParseChapters(`{"chapters":[]}`, nil); err == nil {
		t.Error("empty chapters accepted")
	}
}

func TestTerms(t *testing.T) {
	c := store.AIContext{
		ShowTitle: "Accidental Tech Podcast", People: []string{"Marco Arment", "John Siracusa"},
		Title: "Liquid Glass Again",
		Notes: `<p>We talk about macOS Tahoe with @caseyliss. Thanks to <a href="https://squarespace.com/atp">Squarespace</a> for sponsoring.</p><p>The apple was red.</p>`,
	}
	got := strings.Join(Terms(c), "|")
	for _, want := range []string{"Marco Arment", "John Siracusa", "Accidental Tech Podcast", "caseyliss", "macOS", "Tahoe", "Squarespace", "Liquid Glass Again"} {
		if !strings.Contains(got, want) {
			t.Errorf("terms %q lack %q", got, want)
		}
	}
	if strings.Contains(got, "|The|") || strings.Contains(got, "https") {
		t.Errorf("terms %q", got)
	}
	if termsBlock(nil) != "" || !strings.Contains(termsBlock([]string{"A", "B"}), "A; B") {
		t.Error("terms block")
	}
}

func TestCost(t *testing.T) {
	if got := costMicros("claude-sonnet-5-5", 1_000_000, 100_000, true); got != 1_500_000 {
		t.Errorf("sonnet batch = %d", got)
	}
	if got := costMicros("claude-haiku-5-5", 50_000, 2_000, false); got != 6_000 {
		t.Errorf("haiku = %d", got)
	}
	if costMicros("claude-haiku-5-5", 150_000, 0, false) != 75_000 {
		t.Error("haiku long-context rate")
	}
	if costMicros("someone-else", 1_000_000, 0, false) != 10_000_000 {
		t.Error("unknown models are charged high")
	}
}

// fakeAnthropic answers Messages and Message Batches requests.
type fakeAnthropic struct {
	mu     sync.Mutex
	bodies map[string][]string // path -> request bodies
	polls  int
	srv    *httptest.Server
}

func newFakeAnthropic(t *testing.T) *fakeAnthropic {
	f := &fakeAnthropic{bodies: map[string][]string{}}
	msg := func(text string, in, out int) map[string]any {
		return map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": "m",
			"content": []any{map[string]any{"type": "text", "text": text}}, "stop_reason": "end_turn",
			"usage": map[string]any{"input_tokens": in, "output_tokens": out}}
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.bodies[r.URL.Path] = append(f.bodies[r.URL.Path], string(b))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		batch := func(status string) map[string]any {
			return map[string]any{"id": "batch_1", "type": "message_batch", "processing_status": status,
				"request_counts": map[string]int{}, "results_url": f.srv.URL + "/v1/messages/batches/batch_1/results",
				"created_at": time.Now().Format(time.RFC3339), "expires_at": time.Now().Add(24 * time.Hour).Format(time.RFC3339)}
		}
		switch r.URL.Path {
		case "/v1/messages":
			json.NewEncoder(w).Encode(msg(`{"sponsors":[{"start_unit":1,"end_unit":1,"brand":"Squarespace"}]}`, 20_000, 500))
		case "/v1/messages/batches":
			json.NewEncoder(w).Encode(batch("in_progress"))
		case "/v1/messages/batches/batch_1":
			f.mu.Lock()
			f.polls++
			status := map[bool]string{true: "in_progress", false: "ended"}[f.polls == 1]
			f.mu.Unlock()
			json.NewEncoder(w).Encode(batch(status))
		case "/v1/messages/batches/batch_1/results":
			w.Header().Set("Content-Type", "application/x-jsonl")
			line, _ := json.Marshal(map[string]any{"custom_id": "episode-1", "result": map[string]any{"type": "succeeded",
				"message": msg(`{"chapters":[{"start_unit":0,"title":"Cold Open"},{"start_unit":2,"title":"macOS Tahoe"}]}`, 20_000, 1_000)}})
			w.Write(append(line, '\n'))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	return f
}

func TestPipeline(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "a.mp3")
	os.WriteFile(audio, []byte("not really audio, but the fake does not mind"), 0o644)

	var sttForm map[string]string
	stt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Write([]byte(`{"ok":true,"busy":false}`))
			return
		}
		if r.URL.Path != "/v1/audio/transcriptions" || r.ContentLength <= 0 {
			t.Errorf("stt %s, length %d", r.URL.Path, r.ContentLength)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Error(err)
		}
		sttForm = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			sttForm[k] = v[0]
		}
		if f, _, err := r.FormFile("file"); err != nil {
			t.Error("no file")
		} else {
			b, _ := io.ReadAll(f)
			sttForm["file"] = string(b)
		}
		json.NewEncoder(w).Encode(map[string]any{"duration": 40, "segments": []map[string]any{
			{"start": 0, "end": 9, "text": "Welcome to the show, everybody."},
			{"start": 9, "end": 19, "text": "This episode is brought to you by Square Space."},
			{"start": 19, "end": 40, "text": "Now, mac OS Tahoe."},
		}})
	}))
	defer stt.Close()
	fa := newFakeAnthropic(t)
	defer fa.srv.Close()

	st, err := store.Open(filepath.Join(dir, "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	user, _ := st.CreateUser("u", false)
	show, _, _ := st.EnsureShow("https://example.com/feed")
	st.Subscribe(user, show, false)
	st.SetUserAIFlags(user, store.AIFlags{Covered: true}) // the server's key pays for their shows
	res, _ := st.ApplyFetch(show, store.ShowUpdate{Title: "Accidental Tech Podcast", Language: "en-us", Next: time.Now(), Episodes: []store.EpisodeUpdate{
		{GUID: "1", Title: "Tahoe", Description: "Thanks to <b>Squarespace</b> for sponsoring. We talk about macOS Tahoe.", PublishedAt: time.Now(),
			EnclosureURL: "https://example.com/1.mp3", EnclosureType: "audio/mpeg"},
	}})
	ep := res.NewEpisodes[0]
	if ep != 1 {
		t.Fatalf("episode id %d: the fake batch answers for episode-1", ep)
	}
	st.PutAsset(store.Asset{EpisodeID: ep, Path: audio, Bytes: 40, SHA256: "x", ContentType: "audio/mpeg", Duration: 40})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	store.VozURL, store.ParakeetURL, store.AnthropicURL = stt.URL+"/v1", "", fa.srv.URL
	t.Cleanup(func() {
		store.VozURL, store.ParakeetURL, store.AnthropicURL = "http://voz:8080/v1", "http://parakeet:8080/v1", ""
	})
	must(st.SetAIKey("anthropic", "test-key"))
	must(st.SetLimits(store.Limits{AIMonthMicros: 1_000_000}))

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	var told int
	m := &Manager{Store: st, Jobs: jobs.New(st, log), Log: log, Changed: func(...int64) { told++ }}
	m.Register()
	ctx := context.Background()
	payload, _ := json.Marshal(job{Episode: ep})

	must(m.runTranscribe(ctx, payload))
	if sttForm["model"] != "voz" || sttForm["response_format"] != "verbose_json" || sttForm["language"] != "en" || !strings.HasPrefix(sttForm["file"], "not really") {
		t.Errorf("stt form = %v", sttForm)
	}
	tr, err := st.Transcript(ep, store.TranscriptSTT)
	if err != nil || !tr.Timed || tr.Engine != "voz" {
		t.Fatalf("transcript %+v %v", tr, err)
	}

	must(m.runSponsors(ctx, payload))
	body := fa.bodies["/v1/messages"][0]
	for _, want := range []string{`"effort":"medium"`, `"model":"claude-haiku-5-5"`, `[u1 00:09] This episode is brought to you by Square Space.`, "Squarespace", "Task: sponsor reads"} {
		if !strings.Contains(body, want) {
			t.Errorf("sponsors request lacks %s: %s", want, body)
		}
	}
	if strings.Contains(body, "cache_control") {
		t.Error("the transcript must not be cached across different models")
	}
	must(m.runSponsors(ctx, payload)) // same transcript: not asked again
	if len(fa.bodies["/v1/messages"]) != 1 {
		t.Error("sponsors asked twice for one transcript")
	}

	// Chapters wait while speaker labels are pending, then run.
	must(m.runChapters(ctx, payload))
	if len(fa.bodies["/v1/messages/batches"]) != 0 {
		t.Fatal("chapters ran before speaker labels")
	}
	if sj, err := st.Claim([]string{JobSpeakers}); err != nil || sj == nil {
		t.Fatalf("speakers job %v %v", sj, err)
	} else {
		st.Done(sj.ID)
	}
	must(m.runChapters(ctx, payload))
	breq := fa.bodies["/v1/messages/batches"][0]
	for _, want := range []string{`"effort":"low"`, `"model":"claude-sonnet-5-5"`, `"custom_id":"episode-1"`, "Task: chapters"} {
		if !strings.Contains(breq, want) {
			t.Errorf("batch request lacks %s: %s", want, breq)
		}
	}
	m.Poll(ctx) // still processing
	if h, _ := st.HasChapters(ep, "generated"); h {
		t.Fatal("chapters before the batch ended")
	}
	m.Poll(ctx)
	chs, err := st.Chapters(user, ep)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range chs {
		got = append(got, fmt.Sprintf("%s/%s/%s/%.0f-%.0f/skip=%v", c.Source, c.Kind, c.Title, c.Start, c.End, c.Skip))
	}
	want := "generated/content/Cold Open/0-19/skip=false sponsor/sponsor/Sponsor: Squarespace/9-19/skip=true generated/content/macOS Tahoe/19-40/skip=false"
	if strings.Join(got, " ") != want {
		t.Errorf("chapters\n got %s\nwant %s", strings.Join(got, " "), want)
	}

	// Spend: Haiku at full price, Sonnet at the batch price.
	spent, _ := st.AISpentThisMonth()
	if wantSpent := costMicros("claude-haiku-5-5", 20_000, 500, false) + costMicros("claude-sonnet-5-5", 20_000, 1_000, true); spent != wantSpent {
		t.Errorf("spent %d, want %d", spent, wantSpent)
	}
	if told < 3 {
		t.Errorf("listeners told %d times", told)
	}
	if ps, _ := st.KVWithPrefix(batchPrefix); len(ps) != 0 {
		t.Errorf("batch still pending: %v", ps)
	}
}

func TestSpendLimit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Manager{Store: st, Jobs: jobs.New(st, log), Log: log}
	m.Register()
	c := store.AIChoice{Provider: "anthropic", Model: "claude-haiku-5-5"}

	// No limit configured: everything runs.
	if !m.allowed(RoleChapters, c, 5_000_000) {
		t.Error("no limit, but refused")
	}
	// The limit is whatever is configured: here $2.
	st.SetLimits(store.Limits{AIMonthMicros: 2_000_000})
	st.RecordAIUsage(0, "anthropic", RoleSponsors, false, 1, 1_750_000)
	// $0.25 left: sponsors may use it; chapters keep a tenth ($0.20) for sponsors.
	if !m.allowed(RoleSponsors, c, 200_000) {
		t.Error("sponsors refused with room left")
	}
	if !m.allowed(RoleChapters, c, 40_000) || m.allowed(RoleChapters, c, 60_000) {
		t.Error("chapters should stop where only the sponsors' reserve is left")
	}
	// Batches in flight count at their estimate.
	st.SetKV(batchPrefix+"7", `{"batch":"b","est_micros":200000}`)
	if m.allowed(RoleSponsors, c, 100_000) {
		t.Error("in-flight batch not counted")
	}
	// A user's own key is never limited.
	if !m.allowed(RoleChapters, store.AIChoice{UserKey: true}, 9_000_000) {
		t.Error("own key limited")
	}

	// Paused work is queued again when the limit is raised.
	st.RecordAIUsage(0, "anthropic", RoleSponsors, false, 1, 50_000) // the limit is reached
	m.wait(RoleSponsors, job{Episode: 7, Priority: PrioNew}, "anthropic", 10_000)
	m.resume()
	if ws, _ := st.KVWithPrefix(waitPrefix); len(ws) != 1 {
		t.Fatalf("resumed with no room: %v", ws)
	}
	// Room overall, but the provider's own limit is spent: it stays parked.
	st.SetLimits(store.Limits{AIMonthMicros: 5_000_000, AIProviderMonthMicros: map[string]int64{"anthropic": 300_000}})
	m.resume()
	if ws, _ := st.KVWithPrefix(waitPrefix); len(ws) != 1 {
		t.Fatalf("resumed past the provider's limit: %v", ws)
	}
	st.SetLimits(store.Limits{AIMonthMicros: 5_000_000})
	m.resume()
	if ws, _ := st.KVWithPrefix(waitPrefix); len(ws) != 0 {
		t.Errorf("not resumed after the limit was raised: %v", ws)
	}
}

func TestPrefetchFollowsConfiguredLimit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Manager{Store: st, Jobs: jobs.New(st, log), Log: log}
	if !m.PrefetchAI() {
		t.Fatal("no limit: prefetch should run")
	}
	// $5 limit, $0.50 spent: prefetch runs unless the projection says otherwise.
	st.SetLimits(store.Limits{AIMonthMicros: 5_000_000})
	st.RecordAIUsage(0, "anthropic", RoleSponsors, false, 1, 500_000)
	spent, projected := m.Projection()
	if spent != 500_000 || projected < spent {
		t.Fatalf("projection %d from %d", projected, spent)
	}
	if want := projected < 4_500_000; m.PrefetchAI() != want {
		t.Fatalf("prefetch %v with projection %d", !want, projected)
	}
	// Four fifths of the limit spent: prefetch stops, whatever the date.
	st.RecordAIUsage(0, "anthropic", RoleSponsors, false, 1, 3_600_000)
	if m.PrefetchAI() {
		t.Fatal("prefetch still on at 82% of the limit")
	}
	// Raising the limit turns it back on (in the first week the projection is spend x4).
	st.SetLimits(store.Limits{AIMonthMicros: 100_000_000})
	if !m.PrefetchAI() {
		t.Fatal("prefetch off after raising the limit")
	}
}

func TestProviderLimitAndBatchSetting(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &Manager{Store: st, Jobs: jobs.New(st, log), Log: log}
	c := store.AIChoice{Provider: "anthropic", Model: "claude-haiku-5-5"}

	// A provider's own limit applies even with no server-wide limit.
	if err := st.SetLimits(store.Limits{AIProviderMonthMicros: map[string]int64{"anthropic": 100_000}}); err != nil {
		t.Fatal(err)
	}
	st.RecordAIUsage(0, "anthropic", RoleSponsors, false, 1, 90_000)
	if m.allowed(RoleSponsors, c, 20_000) {
		t.Error("over the provider's own limit, but allowed")
	}
	if !m.allowed(RoleSponsors, c, 5_000) {
		t.Error("within the provider's own limit, but refused")
	}
	if !m.allowed(RoleSponsors, store.AIChoice{Provider: "fireworks"}, 50_000) {
		t.Error("another provider is not limited")
	}
	// A provider limit of 0 removes it.
	if err := st.SetLimits(store.Limits{AIProviderMonthMicros: map[string]int64{"anthropic": 0}}); err != nil {
		t.Fatal(err)
	}
	if l, _ := st.Limits(); len(l.AIProviderMonthMicros) != 0 {
		t.Errorf("zero limit kept: %v", l.AIProviderMonthMicros)
	}
	if err := st.SetLimits(store.Limits{AIProviderMonthMicros: map[string]int64{"nope": 5}}); err == nil {
		t.Error("unknown provider accepted")
	}

	if !m.Batch() {
		t.Error("batch should be the default")
	}
	st.SetKV(BatchKey, "off")
	if m.Batch() {
		t.Error("batch still on after turning it off")
	}
}

func TestOutputEstimate(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"), make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := &Manager{Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if got := m.estOut(RoleChapters, estOutChapters); got != estOutChapters {
		t.Fatalf("no history: %d", got)
	}
	for i := 1; i <= 100; i++ {
		m.noteOutput(RoleChapters, int64(i*100)) // only the last 50 are kept: 5100..10000
	}
	if got := m.estOut(RoleChapters, estOutChapters); got != 9800*5/4 { // nearest rank: the 48th of 50
		t.Fatalf("p95 plus a quarter: %d", got)
	}
	for range 50 {
		m.noteOutput(RoleSponsors, 20000)
	}
	if got := m.estOut(RoleSponsors, estOutSponsors); got != maxTokens {
		t.Fatalf("capped: %d", got)
	}
}
