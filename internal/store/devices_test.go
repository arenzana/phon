// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"testing"
	"time"
)

func TestPrimaryDevice(t *testing.T) {
	s := testStore(t)
	day := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return day }
	u, _ := s.CreateUser("u", false)
	if d := s.PrimaryDevice(u); d != "" {
		t.Fatalf("no devices: %q", d)
	}
	// A browser used on five days, the iPhone (native) on three, the iPad
	// once, yesterday: the iPhone, not the most recent or the most used.
	for i := 0; i < 5; i++ {
		s.Now = func() time.Time { return day.AddDate(0, 0, i) }
		s.SeenDevice(u, "web-a", "server")
	}
	for i := 0; i < 3; i++ {
		s.Now = func() time.Time { return day.AddDate(0, 0, i) }
		s.SeenDevice(u, "iphone", "device")
	}
	s.Now = func() time.Time { return day.AddDate(0, 0, 6) }
	s.SeenDevice(u, "ipad", "device")
	s.SeenDevice(u, "web-b", "server")
	if d := s.PrimaryDevice(u); d != "iphone" {
		t.Fatalf("primary %q, want iphone", d)
	}
	// Forty days on, only the browser has been used lately.
	s.Now = func() time.Time { return day.AddDate(0, 0, 40) }
	s.SeenDevice(u, "web-b", "server")
	if d := s.PrimaryDevice(u); d != "web-b" {
		t.Fatalf("primary after a month %q, want web-b", d)
	}

	// Noted devices: a play names its device; background work the primary.
	show, _, _ := s.EnsureShow("https://example.com/f")
	s.Subscribe(u, show, true)
	res, _ := s.ApplyFetch(show, ShowUpdate{Title: "S", Next: time.Now(), Episodes: []EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now(), EnclosureURL: "https://example.com/a.mp3"},
		{GUID: "2", Title: "Two", PublishedAt: time.Now(), EnclosureURL: "https://example.com/b.mp3"}}})
	e1, e2 := res.NewEpisodes[0], res.NewEpisodes[1]
	s.NoteAIDevice(e1, u, "ipad", DevicePlayed)
	if d, why := s.AIDeviceFor(e1); d != "ipad" || why != DevicePlayed {
		t.Fatalf("played: %q %q", d, why)
	}
	s.NoteAIDevice(e1, u, "", "")
	if d, why := s.AIDeviceFor(e1); d != "web-b" || why != DevicePrimary {
		t.Fatalf("background: %q %q", d, why)
	}
	// Never noted (or noted the old way): a subscriber's primary device.
	s.SetKV(aiDevicePrefix+"2", "old-recent")
	if d, why := s.AIDeviceFor(e2); d != "web-b" || why != DevicePrimary {
		t.Fatalf("fallback: %q %q", d, why)
	}

	s.RecordVozCall(e1, "transcribe", "voz", "ipad", DevicePlayed)
	s.RecordVozCall(e2, "transcribe", "voz", "web-b", DevicePrimary)
	s.RecordVozCall(e2, "diarize", "who", "web-b", DevicePrimary)
	s.RecordVozCall(e2, "transcribe", "parakeet", "web-b", DevicePrimary)
	ds, err := s.VozDevices(day.AddDate(0, 0, 40).Format("2006-01"))
	if err != nil || len(ds) != 2 || ds[0].Device != "web-b" || ds[0].Calls != 2 {
		t.Fatalf("voz devices %+v %v", ds, err)
	}
}

func TestPendingSteps(t *testing.T) {
	s := testStore(t)
	now := time.Now().UnixMilli()
	for _, j := range []struct {
		kind  string
		after int64
	}{{"ai.chapters", 0}, {"analysis", 0}, {"ai.sponsors", now + 3600_000}, {"palette", 0}} {
		if _, err := s.db.Exec(`INSERT INTO jobs (kind, payload, run_after, created_at) VALUES (?, '{"episode":5}', ?, ?)`, j.kind, j.after, now); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.PendingSteps(5); len(got) != 2 || got[0] != "analysis" || got[1] != "chapters" {
		t.Fatalf("pending %v", got)
	}
}
