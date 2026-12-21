// SPDX-License-Identifier: AGPL-3.0-or-later

package dai

import (
	"context"
	"math"
	"os/exec"
	"path/filepath"
	"testing"
)

// gen renders a lavfi graph to an mp3.
func gen(t *testing.T, out, graph string) string {
	t.Helper()
	if b, err := exec.Command("ffmpeg", "-v", "error", "-f", "lavfi", "-i", graph, "-ac", "1", "-b:a", "64k", out).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, b)
	}
	return out
}

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

func TestInsertedAndRecurring(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	// Programme parts and ads: different noise colours and seeds, plus tones, so each is distinct.
	part := func(seed, d int, f int) string {
		return "anoisesrc=d=" + itoa(d) + ":c=pink:seed=" + itoa(seed) + ":a=0.3[n" + itoa(seed) + "];sine=f=" + itoa(f) + ":d=" + itoa(d) + "[s" + itoa(seed) + "];[n" + itoa(seed) + "][s" + itoa(seed) + "]amix=inputs=2"
	}
	cat := func(name string, parts ...string) string {
		graph := ""
		labels := ""
		for i, p := range parts {
			graph += p + "[p" + itoa(i) + "];"
			labels += "[p" + itoa(i) + "]"
		}
		graph += labels + "concat=n=" + itoa(len(parts)) + ":v=0:a=1"
		return gen(t, filepath.Join(dir, name), graph)
	}
	c1, c2, c3 := part(1, 60, 220), part(2, 90, 330), part(3, 40, 440)
	adX, adY := part(7, 20, 550), part(9, 25, 660)
	// Phon's copy: an ad after the first part. The second fetch: a different pre-roll, no mid-roll.
	first := cat("first.mp3", c1, adX, c2)
	second := cat("second.mp3", adY, c1, c2)
	ctx := context.Background()
	a, err := Fingerprint(ctx, "", first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Fingerprint(ctx, "", second)
	if err != nil {
		t.Fatal(err)
	}
	spans := Inserted(a, b)
	if len(spans) != 1 || !near(spans[0].Start, 60, 0.6) || !near(spans[0].End, 80, 0.6) {
		t.Fatalf("inserted: %+v", spans)
	}
	// The same episode fetched twice with the same ads: nothing inserted.
	if s := Inserted(a, a); len(s) != 0 {
		t.Fatalf("identical: %+v", s)
	}
	// Unrelated audio: not the same episode, no answer.
	other := cat("other.mp3", c3, adY)
	o, _ := Fingerprint(ctx, "", other)
	if s := Inserted(a, o); s != nil {
		t.Fatalf("unrelated: %+v", s)
	}
	// The ad found by the diff is found again in another episode, at its place there.
	print := Slice(a, spans[0])
	third := cat("third.mp3", c3, adX, part(4, 30, 770))
	c, _ := Fingerprint(ctx, "", third)
	where, ok := Find(c, Index(c), print)
	if !ok || !near(where.Start, 40, 0.8) || !near(where.End, 60, 0.8) {
		t.Fatalf("recurring: %+v %v", where, ok)
	}
	if _, ok := Find(o, Index(o), print); ok {
		t.Fatal("recurring ad found where it is not")
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for ; i > 0; i /= 10 {
		s = string(rune('0'+i%10)) + s
	}
	return s
}
