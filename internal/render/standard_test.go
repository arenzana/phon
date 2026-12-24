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
		{Start: 10, End: 10.6},   // a phrase pause (< 0.8): left alone
		{Start: 2, End: 2.8},     // exactly the minimum: 0.3 s skipped
		{Start: 20, End: 23},     // long
		{Start: 22.5, End: 24.0}, // overlaps the one before: merged
		{Start: 30, End: 30.799}, // just under
		{Start: 40, End: 40.5},   // two short pauses that touch:
		{Start: 40.5, End: 41},   // merged first, so 1 s, shortened
	})
	want := [][2]float64{{2.25, 2.55}, {20.25, 23.75}, {40.25, 40.75}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("map %v, want %v", got, want)
	}
	for _, sp := range got {
		if sp[1]-sp[0] < 0.3-1e-9 {
			t.Fatalf("span %v under 0.3 s", sp)
		}
	}
	if m := SilenceMap(nil); m == nil || len(m) != 0 {
		t.Fatalf("no silences: %v", m)
	}
	if SilenceEdge != 0.25 || SilenceMapMin != 0.8 || SilenceMapVersion != 2 {
		t.Fatal("constants moved: the web player and the native app match these")
	}
	// The analysis still lists every silence from 0.55 s and the renders
	// still keep 0.30 s: only the map's rule changed.
	if SilenceMin != 0.55 || SilenceKeep != 0.30 {
		t.Fatal("analysis constants moved")
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
