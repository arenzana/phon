// SPDX-License-Identifier: AGPL-3.0-or-later

package api

// Level is the API level in GET /api/server: an integer bumped on every
// breaking change, so apps can say "update your server" (docs/api.md,
// "Versions"). Features lists optional abilities an app may check for.
const Level = 1

var Features = []string{"share_links", "edge_transcription", "clips", "bookmarks", "access_codes", "wire_names_phon", "listening_stats"}
