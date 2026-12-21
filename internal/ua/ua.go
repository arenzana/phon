// SPDX-License-Identifier: AGPL-3.0-or-later

// Package ua is the User-Agent Phon sends to publishers and directories.
// It names the server it runs on, so a self-hosted server identifies
// itself, not someone else's.
package ua

import (
	"strings"
	"sync/atomic"
)

var value atomic.Value

func init() { value.Store("Phon (+https://github.com/arenzana/phon)") }

// Set uses the version and the server's public address:
// "Phon/0.1.0 (+https://example.org)". A development build ("dev", or a
// commit) is sent as plain "Phon".
func Set(version, origin string) {
	name := "Phon"
	if v := strings.TrimPrefix(version, "v"); v != "" && v[0] >= '0' && v[0] <= '9' {
		name += "/" + v
	}
	if origin == "" {
		origin = "https://github.com/arenzana/phon"
	}
	value.Store(name + " (+" + origin + ")")
}

// String is the User-Agent to send.
func String() string { return value.Load().(string) }
