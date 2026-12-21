// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"io"
	"net/http"
	"strings"

	"phon/internal/ua"
)

// ServeRemote passes a publisher's audio file through (a show's
// podcast:trailer), Range included, so browsers play it from Phon's own
// origin and the publisher sees the server, not the listener. Only audio or
// video answers are passed on.
func (m *Manager) ServeRemote(w http.ResponseWriter, r *http.Request, url string) {
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		http.Error(w, "not available", http.StatusNotFound)
		return
	}
	req.Header.Set("User-Agent", ua.String())
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	res, err := m.Client.Do(req)
	if err != nil {
		http.Error(w, "the publisher's file is not available", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	ct := strings.ToLower(res.Header.Get("Content-Type"))
	if res.StatusCode != http.StatusOK && res.StatusCode != http.StatusPartialContent {
		http.Error(w, "the publisher's file is not available", http.StatusBadGateway)
		return
	}
	if !strings.HasPrefix(ct, "audio/") && !strings.HasPrefix(ct, "video/") {
		if ct != "" && ct != "application/octet-stream" && ct != "binary/octet-stream" {
			http.Error(w, "not audio", http.StatusBadGateway)
			return
		}
		ct = "audio/mpeg"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, max-age=3600")
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if v := res.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	w.WriteHeader(res.StatusCode)
	if r.Method != http.MethodHead {
		io.Copy(w, res.Body)
	}
}
