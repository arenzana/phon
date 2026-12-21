// SPDX-License-Identifier: AGPL-3.0-or-later

// Package envx reads the server's settings from the environment. Wilco was
// now Phon: every setting is PHON_<NAME>, and the old WILCO_<NAME> is still
// read when PHON_<NAME> is not set (for now; it may be removed later).
package envx

import (
	"os"
	"strings"
)

// Lookup returns PHON_<name> if set, else WILCO_<name>. name may be given
// with either prefix or none: "ORIGIN", "PHON_ORIGIN" and "WILCO_ORIGIN"
// are the same setting.
func Lookup(name string) (string, bool) {
	name = strings.TrimPrefix(strings.TrimPrefix(name, "WILCO_"), "PHON_")
	if v, ok := os.LookupEnv("PHON_" + name); ok {
		return v, true
	}
	return os.LookupEnv("WILCO_" + name)
}

// Get is Lookup's value, "" when neither is set.
func Get(name string) string {
	v, _ := Lookup(name)
	return v
}
