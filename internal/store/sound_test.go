// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"testing"
	"time"
)

// allOff is the old "processing off": every tile off.
const allOff = `{"hum":"off","rumble":0,"denoise":"off","clarity":false,"deess":false,"compress":false,"mono":false,"trim":false,"loudness":0,"bleep":"off"}`

// with returns allOff with one field changed.
func with(field, value string) string {
	var m map[string]json.RawMessage
	json.Unmarshal([]byte(allOff), &m)
	m[field] = json.RawMessage(value)
	b, _ := json.Marshal(m)
	return string(b)
}

// undo0027 takes a database back to before migration 0027 so a test can
// seed old data and run it.
func undo0027(t *testing.T, s *Store) {
	t.Helper()
	for _, q := range []string{
		`ALTER TABLE subscriptions DROP COLUMN sound_processing`,
		`ALTER TABLE subscriptions DROP COLUMN skip_silences`,
		`UPDATE users SET settings = json_remove(settings, '$.sound_processing', '$.skip_silences'),
			settings_times = json_remove(settings_times, '$."sound_processing"', '$."skip_silences"')`,
		`DELETE FROM schema_migrations WHERE name = 'migrations/0027_sound_switch.sql'`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

type userCase struct {
	name       string
	audio      string // settings.audio JSON; "" = none
	proc, skip bool
}

// The user default: any tile on (the tile table in docs/api.md) means
// processing on; trim becomes skip_silences; no settings.audio gets the old
// defaults (on, off).
var userCases = []userCase{
	{"no audio settings", "", true, false},
	{"all off", allOff, false, false},
	{"voice: denoise", with("denoise", `"afftdn"`), true, false},
	{"voice: rnnoise", with("denoise", `"rnnoise"`), true, false},
	{"voice: clarity", with("clarity", `true`), true, false},
	{"voice: deess", with("deess", `true`), true, false},
	{"hum: auto", with("hum", `"auto"`), true, false},
	{"hum: 50", with("hum", `"50"`), true, false},
	{"bass: rumble 150", with("rumble", `150`), true, false},
	{"bass: rumble 120", with("rumble", `120`), true, false},
	{"rumble 80 is not the bass tile", with("rumble", `80`), false, false},
	{"level: loudness", with("loudness", `-16`), true, false},
	{"level: compress", with("compress", `true`), true, false},
	{"mono", with("mono", `true`), true, false},
	{"trim alone", with("trim", `true`), false, true},
	{"bleep is not a tile", with("bleep", `"bleep"`), false, false},
	{"partial: trim only, defaults fill the rest", `{"trim":true}`, true, true},
	{"denoise left out: its default (afftdn) is on", `{"hum":"off","rumble":0,"clarity":false,"deess":false,"loudness":0}`, true, false},
	{"rumble left out: 80 is not the bass tile", `{"hum":"off","denoise":"off","clarity":false,"deess":false,"loudness":0}`, false, false},
	{"loudness left out: -16 is the level tile", `{"hum":"off","rumble":0,"denoise":"off","clarity":false,"deess":false}`, true, false},
	{"clarity left out: on by default", `{"hum":"off","rumble":0,"denoise":"off","deess":false,"loudness":0}`, true, false},
	{"deess left out: on by default", `{"hum":"off","rumble":0,"denoise":"off","clarity":false,"loudness":0}`, true, false},
	{"hum left out: auto by default", `{"rumble":0,"denoise":"off","clarity":false,"deess":false,"loudness":0}`, true, false},
	{"compress, mono and trim left out: off by default", `{"hum":"off","rumble":0,"denoise":"off","clarity":false,"deess":false,"loudness":0}`, false, false},
	{"empty object: the defaults", `{}`, true, false},
	{"production default", `{"clarity":true,"compress":false,"deess":true,"denoise":"afftdn","hum":"off","loudness":0,"mono":false,"rumble":0,"trim":false}`, true, false},
}

func TestMigration0027Users(t *testing.T) {
	s := testStore(t)
	undo0027(t, s)
	ids := map[string]int64{}
	for i, c := range userCases {
		u, err := s.CreateUser(fmt.Sprintf("u%d", i), false)
		must(t, err)
		ids[c.name] = u
		settings := `{"speed":1.5}`
		if c.audio != "" {
			settings = `{"speed":1.5,"audio":` + c.audio + `}`
		}
		_, err = s.db.Exec(`UPDATE users SET settings = ? WHERE id = ?`, settings, u)
		must(t, err)
	}
	bad, _ := s.CreateUser("bad", false)
	_, err := s.db.Exec(`UPDATE users SET settings = 'not json' WHERE id = ?`, bad)
	must(t, err)
	must(t, s.migrate())

	for _, c := range userCases {
		var proc, skip, speed, audio string
		must(t, s.db.QueryRow(`SELECT json_extract(settings, '$.sound_processing'), json_extract(settings, '$.skip_silences'),
			json_extract(settings, '$.speed'), coalesce(json(json_extract(settings, '$.audio')), '')
			FROM users WHERE id = ?`, ids[c.name]).Scan(&proc, &skip, &speed, &audio))
		if proc != fmt.Sprint(b2i(c.proc)) || skip != fmt.Sprint(b2i(c.skip)) {
			t.Errorf("%s: sound_processing %s skip_silences %s, want %v %v", c.name, proc, skip, c.proc, c.skip)
		}
		if speed != "1.5" {
			t.Errorf("%s: other settings changed: speed %s", c.name, speed)
		}
		// settings.audio stays as it was (old native builds read it).
		if c.audio != "" {
			var a, b any
			json.Unmarshal([]byte(c.audio), &a)
			json.Unmarshal([]byte(audio), &b)
			if fmt.Sprint(a) != fmt.Sprint(b) {
				t.Errorf("%s: settings.audio changed: %s", c.name, audio)
			}
		}
	}
	var raw string
	must(t, s.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, bad).Scan(&raw))
	if raw != "not json" {
		t.Fatalf("unreadable settings rewritten: %q", raw)
	}
}

// Per show: only an override that sets a processing field gets a
// sound_processing value (the tiles of what the person heard on the show:
// override over their default over the server's); skip_silences only where
// the override sets trim. A field the override leaves out stays null.
func TestMigration0027Shows(t *testing.T) {
	s := testStore(t)
	undo0027(t, s)
	type showCase struct {
		name, userAudio, override string
		proc, skip                *bool
	}
	on, off := true, false
	cases := []showCase{
		{"missing override", allOff, "", nil, nil},
		{"null override", allOff, "null", nil, nil},
		{"invalid override", allOff, "{nope", nil, nil},
		{"trim alone", allOff, `{"trim":true}`, nil, &on},
		{"trim false", "", `{"trim":false}`, nil, &off},
		{"hum alone over all off", allOff, `{"hum":"auto"}`, &on, nil},
		{"each tile: voice", allOff, `{"clarity":true}`, &on, nil},
		{"each tile: bass", allOff, `{"rumble":150}`, &on, nil},
		{"each tile: level", allOff, `{"loudness":-16}`, &on, nil},
		{"each tile: compress", allOff, `{"compress":true}`, &on, nil},
		{"each tile: mono", allOff, `{"mono":true}`, &on, nil},
		{"all off", "", allOff, &off, &off},
		{"mono off over all off", allOff, `{"mono":false}`, &off, nil},
		{"hum off over the defaults: voice still on", "", `{"hum":"off"}`, &on, nil},
		{"hum off over a user with only hum on", with("hum", `"auto"`), `{"hum":"off"}`, &off, nil},
		{"production override", `{"clarity":true,"compress":false,"deess":true,"denoise":"afftdn","hum":"off","loudness":0,"mono":false,"rumble":0,"trim":false}`,
			`{"hum":"auto","trim":true,"loudness":-16}`, &on, &on},
		{"codec only: no processing field", allOff, `{"codec":"opus"}`, nil, nil},
	}
	now := time.Now()
	type ref struct{ user, show, ep int64 }
	refs := make([]ref, len(cases))
	for i, c := range cases {
		u, err := s.CreateUser(fmt.Sprintf("u%d", i), false)
		must(t, err)
		show, _, err := s.EnsureShow(fmt.Sprintf("https://show%d.example.com/feed", i))
		must(t, err)
		res, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(i, now)}, Next: now})
		must(t, err)
		must(t, s.Subscribe(u, show, false))
		if c.userAudio != "" {
			_, err = s.db.Exec(`UPDATE users SET settings = json_set('{}', '$.audio', json(?)) WHERE id = ?`, c.userAudio, u)
			must(t, err)
		}
		_, err = s.db.Exec(`UPDATE subscriptions SET audio = ? WHERE user_id = ? AND show_id = ?`, c.override, u, show)
		must(t, err)
		refs[i] = ref{u, show, res.NewEpisodes[0]}
	}
	must(t, s.migrate())
	str := func(b *bool) string {
		if b == nil {
			return "null"
		}
		return fmt.Sprint(*b)
	}
	for i, c := range cases {
		sh, err := s.SubscribedShow(refs[i].user, refs[i].show)
		must(t, err)
		if str(sh.SoundProcessing) != str(c.proc) || str(sh.SkipSilences) != str(c.skip) {
			t.Errorf("%s: sound_processing %s skip_silences %s, want %s %s", c.name,
				str(sh.SoundProcessing), str(sh.SkipSilences), str(c.proc), str(c.skip))
		}
		var audio string
		must(t, s.db.QueryRow(`SELECT audio FROM subscriptions WHERE user_id = ? AND show_id = ?`, refs[i].user, refs[i].show).Scan(&audio))
		if audio != c.override {
			t.Errorf("%s: subscriptions.audio changed to %q", c.name, audio)
		}
		// skip_silences equals the old effective trim (override, then the
		// user's, then off): nothing flips at the switchover.
		trim := false
		for _, layer := range []string{c.userAudio, c.override} {
			var a struct {
				Trim *bool `json:"trim"`
			}
			if json.Unmarshal([]byte(layer), &a) == nil && a.Trim != nil {
				trim = *a.Trim
			}
		}
		snd, err := s.SoundFor(refs[i].user, refs[i].ep)
		must(t, err)
		if snd.SkipSilences != trim || sh.EffectiveSkipSilences != trim {
			t.Errorf("%s: effective skip_silences %v (show %v), old trim %v", c.name, snd.SkipSilences, sh.EffectiveSkipSilences, trim)
		}
		if snd.Processing != sh.EffectiveSoundProcessing {
			t.Errorf("%s: SoundFor %v, show effective %v", c.name, snd.Processing, sh.EffectiveSoundProcessing)
		}
	}
}

// The new keys carry the stamps of the audio settings they come from, so
// the latest change of each key still wins; a person who never changed
// audio settings gets no stamp (any change wins). Positions are left
// alone, even one past the episode's duration (none on production; the
// guard is that the migration never touches them).
func TestMigration0027StampsAndPositions(t *testing.T) {
	s := testStore(t)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	now := time.Now()
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	must(t, err)
	e := res.NewEpisodes[0]
	stamped, _ := s.CreateUser("stamped", false)
	plain, _ := s.CreateUser("plain", false)
	must(t, s.Subscribe(plain, show, false))
	must(t, s.SetState(plain, e, "queued", 0))
	_, err = s.SetPosition(plain, e, 99999, now.UnixMilli()) // past the 3600 s duration
	must(t, err)
	undo0027(t, s)
	_, err = s.db.Exec(`UPDATE users SET settings = ?, settings_times = ? WHERE id = ?`,
		`{"audio":`+with("trim", "true")+`}`, `{"audio.trim":1000,"audio.hum":2000,"speed":5000}`, stamped)
	must(t, err)
	must(t, s.migrate())
	var times string
	must(t, s.db.QueryRow(`SELECT settings_times FROM users WHERE id = ?`, stamped).Scan(&times))
	var tm map[string]int64
	must(t, json.Unmarshal([]byte(times), &tm))
	if tm["sound_processing"] != 2000 || tm["skip_silences"] != 2000 || tm["speed"] != 5000 {
		t.Fatalf("stamps: %s", times)
	}
	must(t, s.db.QueryRow(`SELECT settings_times FROM users WHERE id = ?`, plain).Scan(&times))
	if times != "{}" {
		t.Fatalf("a person with no audio stamps got %s", times)
	}
	var pos float64
	must(t, s.db.QueryRow(`SELECT position FROM user_episodes WHERE user_id = ? AND episode_id = ?`, plain, e).Scan(&pos))
	if pos != 99999 {
		t.Fatalf("position changed: %v", pos)
	}

	// settings_patch: a change older than the key's stamp loses, a newer one wins.
	patch := func(u int64, body string, at int64) {
		raw := json.RawMessage(body)
		must(t, s.UpdateUser(u, UserPatch{SettingsPatch: &raw, SettingsAt: at}))
	}
	patch(stamped, `{"skip_silences":false}`, 1500)
	if snd, _ := s.SoundFor(stamped, e); !snd.SkipSilences {
		t.Fatal("an older change won")
	}
	patch(stamped, `{"skip_silences":false}`, 2500)
	if snd, _ := s.SoundFor(stamped, e); snd.SkipSilences {
		t.Fatal("a newer change lost")
	}
	if snd, _ := s.SoundFor(stamped, e); snd.Processing || snd.ProcessingFrom != "user" {
		t.Fatalf("processing: %+v (trim alone is not a processing tile)", snd)
	}
}

// Defaults and per-show values: null follows the default, the latest
// change of each default key wins, and only booleans are accepted.
func TestSoundSettings(t *testing.T) {
	s := testStore(t)
	u, _ := s.CreateUser("u", false)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	must(t, s.Subscribe(u, show, false))
	now := time.Now()
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	must(t, err)
	e := res.NewEpisodes[0]
	// A new person: processing on, skip off, from the server's default.
	_, err = s.db.Exec(`UPDATE users SET settings = '{}' WHERE id = ?`, u)
	must(t, err)
	if snd, _ := s.SoundFor(u, e); !snd.Processing || snd.SkipSilences || snd.ProcessingFrom != "default" {
		t.Fatalf("new person: %+v", snd)
	}
	patch := func(body string, at int64) error {
		raw := json.RawMessage(body)
		return s.UpdateUser(u, UserPatch{SettingsPatch: &raw, SettingsAt: at})
	}
	must(t, patch(`{"sound_processing":false,"skip_silences":true}`, now.UnixMilli()))
	if snd, _ := s.SoundFor(u, e); snd.Processing || !snd.SkipSilences || snd.ProcessingFrom != "user" {
		t.Fatalf("defaults: %+v", snd)
	}
	// Per key: an older device's change to one key does not undo the other.
	must(t, patch(`{"sound_processing":true}`, now.Add(-time.Minute).UnixMilli()))
	if snd, _ := s.SoundFor(u, e); snd.Processing {
		t.Fatal("an older change won")
	}
	must(t, patch(`{"skip_silences":false}`, now.Add(time.Second).UnixMilli()))
	if snd, _ := s.SoundFor(u, e); snd.Processing || snd.SkipSilences {
		t.Fatalf("per-key merge: %+v", snd)
	}
	for _, bad := range []string{`{"sound_processing":"yes"}`, `{"skip_silences":1}`} {
		if err := patch(bad, 0); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}

	set := func(field, v string) error {
		p := SubscriptionPatch{}
		o := OptionalJSON{Set: true, Raw: json.RawMessage(v)}
		if field == "sound_processing" {
			p.SoundProcessing = o
		} else {
			p.SkipSilences = o
		}
		return s.UpdateSubscription(u, show, p)
	}
	must(t, set("sound_processing", "true"))
	must(t, set("skip_silences", "true"))
	sh, _ := s.SubscribedShow(u, show)
	if sh.SoundProcessing == nil || !*sh.SoundProcessing || sh.SkipSilences == nil || !*sh.SkipSilences ||
		!sh.EffectiveSoundProcessing || !sh.EffectiveSkipSilences {
		t.Fatalf("show values: %+v", sh.Subscription)
	}
	if snd, _ := s.SoundFor(u, e); !snd.Processing || !snd.SkipSilences || snd.ProcessingFrom != "show" {
		t.Fatalf("show over default: %+v", snd)
	}
	// null: back to the default (off, off).
	must(t, set("sound_processing", "null"))
	must(t, set("skip_silences", "null"))
	sh, _ = s.SubscribedShow(u, show)
	if sh.SoundProcessing != nil || sh.SkipSilences != nil || sh.EffectiveSoundProcessing || sh.EffectiveSkipSilences {
		t.Fatalf("null: %+v", sh.Subscription)
	}
	b, _ := json.Marshal(sh)
	for _, k := range []string{`"sound_processing":null`, `"skip_silences":null`, `"effective_sound_processing":false`, `"effective_skip_silences":false`} {
		if !contains(string(b), k) {
			t.Fatalf("show JSON lacks %s: %s", k, b)
		}
	}
	for _, bad := range []string{`"yes"`, `1`, `{}`} {
		if err := set("sound_processing", bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	// Old audio fields are still accepted.
	must(t, s.UpdateSubscription(u, show, SubscriptionPatch{Audio: OptionalJSON{Set: true, Raw: json.RawMessage(`{"hum":"off"}`)}}))
	if snd, _ := s.SoundFor(u, e); snd.Processing {
		t.Fatal("the old audio override selected processing")
	}
	// Somebody who does not follow the show: their defaults.
	o, _ := s.CreateUser("o", false)
	if snd, err := s.SoundFor(o, e); err != nil || !snd.Processing || snd.ProcessingFrom != "default" {
		t.Fatalf("not following: %+v %v", snd, err)
	}
	if _, err := s.SoundFor(o, 99999); err != ErrNotFound {
		t.Fatalf("missing episode: %v", err)
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && (s[:len(sub)] == sub || contains(s[1:], sub)))
}

// The legacy clean-up removes every rendition but the standard one, and
// keeps those pending or running, used in the last 24 h, or the only
// processed copy of an episode whose standard rendition is not ready.
func TestLegacyRenditions(t *testing.T) {
	s := testStore(t)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	now := time.Now()
	var eps []EpisodeUpdate
	for i := range 7 {
		eps = append(eps, ep(i+1, now.Add(-time.Duration(i)*time.Hour)))
	}
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: eps, Next: now})
	must(t, err)
	e := res.NewEpisodes
	const std = "std1-c1-e2"
	old := now.Add(-72 * time.Hour).UnixMilli()
	put := func(episode int64, key, status string, usedAt int64) {
		t.Helper()
		_, err := s.db.Exec(`INSERT INTO renditions (episode_id, stage, key, settings, status, path, bytes, content_type, duration, created_at, last_used_at)
			VALUES (?, 'final', ?, '{}', ?, ?, 100, 'audio/mp4', 60, ?, ?)`, episode, key, status, "/m/"+key, old, usedAt)
		must(t, err)
	}
	put(e[0], std, "ready", old)
	put(e[0], "A", "ready", old) // std1 ready: goes
	put(e[1], "B", "ready", old) // no std1, two copies: the older goes
	put(e[1], "C", "ready", old+1000)
	put(e[2], "D", "ready", old) // no std1, only copy: kept
	put(e[3], std, "ready", old)
	put(e[3], "E", "ready", now.Add(-time.Hour).UnixMilli()) // used an hour ago: kept
	put(e[4], std, "ready", old)
	put(e[4], "F", "pending", old) // kept
	put(e[4], "G", "running", old) // kept
	put(e[4], "H", "failed", old)  // goes
	put(e[5], std, "failed", old)
	put(e[5], "I", "ready", old) // std1 not ready: the only copy, kept
	put(e[6], "J", "ready", old) // no std1; J and K used at the same time: one kept
	put(e[6], "K", "ready", old)

	list, err := s.LegacyRenditions(std, now.Add(-KeepRecentRendition), 1000)
	must(t, err)
	var keys []string
	var bytes int64
	for _, l := range list {
		keys = append(keys, l.Key)
		bytes += l.Bytes
		if l.Key == std {
			t.Fatal("the standard rendition listed")
		}
		if l.Show != "S" || l.Episode == "" {
			t.Fatalf("names: %+v", l)
		}
	}
	sort.Strings(keys)
	if fmt.Sprint(keys) != "[A B H J]" || bytes != 400 {
		t.Fatalf("would remove %v (%d bytes), want [A B H J]", keys, bytes)
	}
	// The window: E goes once its hour is older than the window.
	list, _ = s.LegacyRenditions(std, now, 1000)
	if len(list) != 5 {
		t.Fatalf("with no window: %d", len(list))
	}
	// Once std1 is ready the last copies go too.
	put(e[2], std, "ready", old)
	list, _ = s.LegacyRenditions(std, now.Add(-KeepRecentRendition), 1000)
	keys = nil
	for _, l := range list {
		keys = append(keys, l.Key)
	}
	sort.Strings(keys)
	if fmt.Sprint(keys) != "[A B D H J]" {
		t.Fatalf("after std1 for D's episode: %v", keys)
	}
}

// Nobody in their Inbox, Queue or prepared, with processing off for the
// show, is in WantingStandard.
func TestWantingStandard(t *testing.T) {
	s := testStore(t)
	show, _, _ := s.EnsureShow("https://example.com/feed")
	var us []int64
	for _, n := range []string{"inbox", "queued", "prepared", "played", "off", "showoff"} {
		u, _ := s.CreateUser(n, false)
		must(t, s.Subscribe(u, show, false))
		us = append(us, u)
	}
	now := time.Now()
	res, err := s.ApplyFetch(show, ShowUpdate{Title: "S", Episodes: []EpisodeUpdate{ep(1, now)}, Next: now})
	must(t, err)
	e := res.NewEpisodes[0]
	must(t, s.SetState(us[0], e, "inbox", 0))
	must(t, s.SetState(us[1], e, "queued", 0))
	must(t, s.SetState(us[2], e, "snoozed", now.Add(time.Hour).UnixMilli()))
	must(t, s.SetPrepared(us[2], e, LevelUsually))
	must(t, s.SetState(us[3], e, "played", 0))
	must(t, s.SetState(us[4], e, "queued", 0))
	must(t, s.SetState(us[5], e, "queued", 0))
	raw := json.RawMessage(`{"sound_processing":false}`)
	must(t, s.UpdateUser(us[4], UserPatch{SettingsPatch: &raw}))
	must(t, s.UpdateSubscription(us[5], show, SubscriptionPatch{SoundProcessing: OptionalJSON{Set: true, Raw: json.RawMessage(`false`)}}))
	got := s.WantingStandard(e)
	if fmt.Sprint(got) != fmt.Sprint(us[:3]) {
		t.Fatalf("wanting %v, want %v", got, us[:3])
	}
}

// Native builds up to 326 PATCH the whole settings object. They predate
// sound_processing and skip_silences, so the server keeps its own values
// and stamps for those two whatever the object carries.
func TestWholeSettingsKeepsSoundKeys(t *testing.T) {
	s := testStore(t)
	clock := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	u, _ := s.CreateUser("u", true)
	raw := json.RawMessage(`{"skip_silences":true,"sound_processing":false}`)
	must(t, s.UpdateUser(u, UserPatch{SettingsPatch: &raw}))
	var times0 string
	must(t, s.db.QueryRow(`SELECT settings_times FROM users WHERE id = ?`, u).Scan(&times0))
	clock = clock.Add(time.Hour)
	for _, whole := range []string{
		`{"speed":1.5}`, // keys missing
		`{"speed":1.5,"skip_silences":false,"sound_processing":true}`, // stale echo
		`{"speed":1.5,"skip_silences":null}`,
	} {
		w := json.RawMessage(whole)
		must(t, s.UpdateUser(u, UserPatch{Settings: &w}))
		var got, times string
		must(t, s.db.QueryRow(`SELECT settings, settings_times FROM users WHERE id = ?`, u).Scan(&got, &times))
		if want := `{"skip_silences":true,"sound_processing":false,"speed":1.5}`; got != want {
			t.Fatalf("%s:\n got %s\nwant %s", whole, got, want)
		}
		var t0, t1 map[string]any
		json.Unmarshal([]byte(times0), &t0)
		json.Unmarshal([]byte(times), &t1)
		for _, k := range soundKeys {
			if t0[k] != t1[k] {
				t.Fatalf("%s: stamp of %s changed: %v -> %v", whole, k, t0[k], t1[k])
			}
		}
	}
	// settings_patch still changes them.
	p := json.RawMessage(`{"skip_silences":false}`)
	must(t, s.UpdateUser(u, UserPatch{SettingsPatch: &p}))
	var got string
	must(t, s.db.QueryRow(`SELECT settings FROM users WHERE id = ?`, u).Scan(&got))
	if !bytes.Contains([]byte(got), []byte(`"skip_silences":false`)) {
		t.Fatalf("patch ignored: %s", got)
	}
}
