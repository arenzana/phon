// SPDX-License-Identifier: AGPL-3.0-or-later

package wire

import (
	"net/http"
	"testing"
)

func TestGetAndSet(t *testing.T) {
	h := http.Header{}
	h.Set("Wilco-Device", "old")
	if Get(h, Device) != "old" {
		t.Fatal("old name not read")
	}
	h.Set(Device, "new")
	if Get(h, Device) != "new" {
		t.Fatal("new name should win")
	}
	out := http.Header{}
	Set(out, Audio, "original")
	if out.Get("X-Phon-Audio") != "original" || out.Get("X-Wilco-Audio") != "original" {
		t.Fatalf("both names: %v", out)
	}
	for n := range Old {
		if Old[n] == "" {
			t.Fatal(n)
		}
	}
}
