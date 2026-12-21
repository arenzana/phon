// SPDX-License-Identifier: AGPL-3.0-or-later

// Package wire names the HTTP headers of Phon's API. They were Wilco's before
// the rename; for now the server reads either name on requests and sends
// both on responses, so older apps and scripts keep working.
package wire

import "net/http"

const (
	CSRF     = "X-Phon"          // any value; required on API writes (with a same-site Origin)
	Client   = "X-Phon-Client"   // "native" from the Apple app
	Effects  = "Phon-Effects"    // "device": the client applies audio effects itself
	Device   = "Phon-Device"     // the client's device id
	Lease    = "Phon-Lease"      // an edge job's lease
	Audio    = "X-Phon-Audio"    // response: which file is served (original, rendition …)
	Filename = "X-Phon-Filename" // response: a clip's file name, URL-escaped
)

// Old maps each header to its name before the rename.
var Old = map[string]string{
	CSRF:     "X-Wilco",
	Client:   "X-Wilco-Client",
	Effects:  "Wilco-Effects",
	Device:   "Wilco-Device",
	Lease:    "Wilco-Lease",
	Audio:    "X-Wilco-Audio",
	Filename: "X-Wilco-Filename",
}

// Get reads a request header under its name or its old one.
func Get(h http.Header, name string) string {
	if v := h.Get(name); v != "" {
		return v
	}
	return h.Get(Old[name])
}

// Set sets a response header under both names.
func Set(h http.Header, name, value string) {
	h.Set(name, value)
	if o := Old[name]; o != "" {
		h.Set(o, value)
	}
}
