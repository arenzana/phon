// SPDX-License-Identifier: AGPL-3.0-or-later

package render

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// The standard key depends only on the versions, never on settings.
func TestStandardKey(t *testing.T) {
	k := StandardKey()
	// The chain's version and both stage versions are in it, so bumping any
	// of them makes a new copy (and the legacy clean-up removes the old).
	if want := "std" + itoa(StandardVersion) + "-c" + itoa(cleanVersion) + "-e" + itoa(editVersion); k != want || !strings.HasPrefix(k, "std1-") {
		t.Fatalf("key %q", k)
	}
	if StandardKey() != k {
		t.Fatal("not stable")
	}
	// The chain is what the doc says, and it is valid.
	s := Standard()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	want := Settings{Hum: "auto", Rumble: 80, Denoise: "off", Compress: true, Loudness: -16, Codec: "aac", Bitrate: "96k", WakeMode: DuckRestore, Bleep: "off"}
	if !reflect.DeepEqual(s, want) || s.Trim || s.Clarity || s.DeEss || s.Mono || s.Unprocessed() {
		t.Fatalf("chain %+v", s)
	}
}

func TestSilenceMap(t *testing.T) {
	got := SilenceMap([]Range{
		{Start: 10, End: 10.5},   // too short (< 0.55): kept as speech
		{Start: 2, End: 2.55},    // exactly the minimum: 0.25 s left
		{Start: 20, End: 23},     // long
		{Start: 22.5, End: 24.0}, // overlaps the one before: merged
		{Start: 30, End: 30.549}, // just under
	})
	want := [][2]float64{{2.15, 2.4}, {20.15, 23.85}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("map %v, want %v", got, want)
	}
	for _, sp := range got {
		if sp[1]-sp[0] < 0.25-1e-9 {
			t.Fatalf("span %v under 0.25 s", sp)
		}
	}
	if m := SilenceMap(nil); m == nil || len(m) != 0 {
		t.Fatalf("no silences: %v", m)
	}
	if SilenceEdge != 0.15 || SilenceMin != 0.55 || SilenceMapVersion != 1 {
		t.Fatal("constants moved: the native Schedule matches these")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
