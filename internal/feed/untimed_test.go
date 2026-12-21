// SPDX-License-Identifier: AGPL-3.0-or-later
package feed

import (
	"strings"
	"testing"
)

func TestSplitText(t *testing.T) {
	long := strings.Repeat("This is a sentence about flying. ", 60)
	segs := SplitText("Steve Giordano: Where the real parallel is ~between ⁓ us. " + long + "Jeb Brooks: Thanks for having me. It is great. Steve Giordano: Of course.\n\nNo label here.")
	if len(segs) < 4 {
		t.Fatalf("not split: %d", len(segs))
	}
	if segs[0].Speaker != "Steve Giordano" || strings.ContainsAny(segs[0].Text, "~⁓") || strings.HasPrefix(segs[0].Text, "Steve") {
		t.Fatalf("first: %+v", segs[0])
	}
	var jeb, last bool
	for _, s := range segs {
		if len(s.Text) > paraChars*2 {
			t.Fatalf("paragraph too long: %d", len(s.Text))
		}
		jeb = jeb || (s.Speaker == "Jeb Brooks" && s.Text == "Thanks for having me. It is great.")
		last = s.Text == "No label here."
	}
	if !jeb || !last {
		t.Fatalf("turns: %+v", segs[len(segs)-3:])
	}
}
