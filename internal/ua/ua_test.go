// SPDX-License-Identifier: AGPL-3.0-or-later

package ua

import "testing"

func TestSet(t *testing.T) {
	Set("v0.1.0", "https://phon.example.org")
	if String() != "Phon/0.1.0 (+https://phon.example.org)" {
		t.Fatal(String())
	}
	Set("c33032e", "")
	if String() != "Phon (+https://github.com/arenzana/phon)" {
		t.Fatal(String())
	}
}
