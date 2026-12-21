// SPDX-License-Identifier: AGPL-3.0-or-later

package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestUserTranscripts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "w.db")
	st, err := Open(path, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	carol, _ := st.CreateUser("carol", false)
	dave, _ := st.CreateUser("dave", false)
	show, _, _ := st.EnsureShow("https://feeds.example/show")
	res, _ := st.ApplyFetch(show, ShowUpdate{Title: "S", Language: "en", Next: time.Now(), Episodes: []EpisodeUpdate{
		{GUID: "1", Title: "One", PublishedAt: time.Now()}, {GUID: "2", Title: "Two", PublishedAt: time.Now()},
	}})
	ep, ep2 := res.NewEpisodes[0], res.NewEpisodes[1]
	// A shared transcript from before the migration.
	if err := st.PutTranscript(ep2, TranscriptSTT, "voz", "en", []byte(`[{"start":0,"end":2,"text":"shared"}]`)); err != nil {
		t.Fatal(err)
	}

	// The migration runs on a database that already has transcripts.
	st.db.Exec(`DROP TABLE user_transcripts`)
	st.db.Exec(`DELETE FROM schema_migrations WHERE name LIKE '%0018_user_transcripts.sql'`)
	st.Close()
	if st, err = Open(path, make([]byte, 32)); err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st.Close()
	if tr, err := st.Transcript(ep2, ""); err != nil || tr.Engine != "voz" || tr.Private {
		t.Fatalf("shared transcript after the migration: %+v %v", tr, err)
	}

	seg := []byte(`[{"start":0,"end":2,"text":"fuck this, mine only"}]`)
	if err := st.PutUserTranscript(carol, ep, "voz 0.7.0", "en", seg); err != nil {
		t.Fatal(err)
	}
	// Shared readers never see it.
	if _, err := st.Transcript(ep, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("shared reader saw a private transcript: %v", err)
	}
	if st.TranscriptStamp(ep) != 0 {
		t.Fatal("private transcript moved the shared stamp")
	}
	st.RefreshProfanity(ep)
	var prof *int
	st.db.QueryRow(`SELECT profanity_count FROM episodes WHERE id = ?`, ep).Scan(&prof)
	if prof != nil {
		t.Fatalf("private transcript counted in the shared profanity count: %d", *prof)
	}
	// Its owner gets it; nobody else does.
	if tr, err := st.TranscriptFor(carol, ep, ""); err != nil || !tr.Private || tr.Source != TranscriptSTT || !tr.Timed {
		t.Fatalf("owner: %+v %v", tr, err)
	}
	if tr, err := st.TranscriptFor(carol, ep, TranscriptSTT); err != nil || !tr.Private {
		t.Fatalf("owner, stt: %+v %v", tr, err)
	}
	if _, err := st.TranscriptFor(carol, ep, TranscriptFeed); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner, feed: %v", err)
	}
	if _, err := st.TranscriptFor(dave, ep, ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user saw it: %v", err)
	}
	// An untimed publisher transcript does not hide it; a timed shared one wins
	// and the private ones go.
	st.PutTranscript(ep, TranscriptFeed, "text", "en", []byte(`[{"text":"untimed"}]`))
	if tr, err := st.TranscriptFor(carol, ep, ""); err != nil || !tr.Private {
		t.Fatalf("untimed feed hid it: %+v %v", tr, err)
	}
	if tr, err := st.TranscriptFor(dave, ep, ""); err != nil || tr.Source != TranscriptFeed {
		t.Fatalf("dave: %+v %v", tr, err)
	}
	st.PutTranscript(ep, TranscriptSTT, "voz", "en", []byte(`[{"start":0,"end":2,"text":"shared"}]`))
	if tr, err := st.TranscriptFor(carol, ep, TranscriptSTT); err != nil || tr.Private {
		t.Fatalf("shared did not win: %+v %v", tr, err)
	}
	if _, err := st.UserTranscript(carol, ep); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private kept under a shared one: %v", err)
	}

	// Deleting the user deletes theirs.
	st.PutUserTranscript(carol, ep2, "voz", "en", seg)
	if err := st.DeleteUser(carol); err != nil {
		t.Fatal(err)
	}
	var n int
	st.db.QueryRow(`SELECT count(*) FROM user_transcripts`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d private transcripts left after the user was deleted", n)
	}
}
