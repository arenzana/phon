// SPDX-License-Identifier: AGPL-3.0-or-later
package envx

import "testing"

func TestLookup(t *testing.T) {
	t.Setenv("WILCO_X1", "old")
	if v := Get("PHON_X1"); v != "old" {
		t.Fatalf("WILCO_ fallback: %q", v)
	}
	t.Setenv("PHON_X1", "new")
	if v := Get("WILCO_X1"); v != "new" {
		t.Fatalf("PHON_ wins: %q", v)
	}
	t.Setenv("PHON_X2", "")
	t.Setenv("WILCO_X2", "old")
	if v, ok := Lookup("X2"); !ok || v != "" {
		t.Fatalf("a set but empty PHON_ still wins: %q %v", v, ok)
	}
	if _, ok := Lookup("X3"); ok {
		t.Fatal("unset")
	}
}
