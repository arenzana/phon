// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"phon/internal/envx"
	"strings"

	"phon/internal/auth"
	"phon/internal/store"
	"phon/web"
)

// webRoutes serves the app: static files, the per-user manifest and icons,
// and index.html for every app route (the app does its own routing).
func webRoutes(mux *http.ServeMux, st *store.Store, authSvc *auth.Service, origins []string) {
	dist := web.Dist()
	files := http.FileServerFS(dist)
	index, _ := fs.ReadFile(dist, "index.html")

	// The app icon is the signed-in user's choice; dark before sign-in.
	icon := func(w http.ResponseWriter, r *http.Request) string {
		if u, ok := authSvc.Authenticate(w, r); ok {
			if su, err := st.User(u.ID); err == nil && store.Icons[su.Icon] {
				return su.Icon
			}
		}
		return "dark"
	}

	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, r *http.Request) {
		ic := icon(w, r)
		bg := map[string]string{"dark": "#7D2335", "light": "#FBF9F6"}[ic] // the icon's field
		type img struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose,omitempty"`
		}
		m := map[string]any{
			"name": "Phon", "short_name": "Phon", "id": "/", "start_url": "/", "scope": "/",
			"display": "standalone", "orientation": "any", "background_color": bg, "theme_color": bg,
			// Android: share a feed or episode link into Phon; Search takes it from there.
			"share_target": map[string]any{"action": "/search", "method": "GET",
				"params": map[string]string{"title": "title", "text": "text", "url": "url"}},
			"categories": []string{"music", "entertainment", "news"},
			"icons": []img{
				{"/icons/" + ic + "-192.png", "192x192", "image/png", "any"},
				{"/icons/" + ic + "-512.png", "512x512", "image/png", "any"},
				{"/icons/" + ic + "-1024.png", "1024x1024", "image/png", "any"},
				{"/icons/" + ic + "-maskable-512.png", "512x512", "image/png", "maskable"},
				{"/icons/mono-512.png", "512x512", "image/png", "monochrome"},
			},
		}
		w.Header().Set("Content-Type", "application/manifest+json")
		w.Header().Set("Cache-Control", "private, no-cache")
		json.NewEncoder(w).Encode(m)
	})

	// Passkeys and links for the native Apple app (native app request 1).
	// Apple's CDN fetches this: 200, application/json, no redirect, no auth.
	appID := envx.Get("PHON_APPLE_APP_ID")
	if appID == "" {
		appID = "76L847LW9X.fm.phon.app"
	}
	aasa, _ := json.Marshal(map[string]any{
		"webcredentials": map[string]any{"apps": []string{appID}},
		"applinks": map[string]any{"details": []map[string]any{{
			"appIDs":     []string{appID},
			"components": []map[string]string{{"/": "/episode/*"}, {"/": "/show/*"}, {"/": "/library/*"}, {"/": "/s/*"}},
		}}},
	})
	// WebAuthn related origins: every address this server answers on, so a
	// passkey made on one (the RP ID) also works on the others (a domain
	// move). Browsers fetch it from https://<RP ID>/.well-known/webauthn.
	related, _ := json.Marshal(map[string]any{"origins": origins})
	mux.HandleFunc("GET /.well-known/webauthn", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(related)
	})

	mux.HandleFunc("GET /.well-known/apple-app-site-association", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Write(aasa)
	})

	// /icon/180.png and friends: the apple-touch-icon and favicon, per user.
	mux.HandleFunc("GET /icon/{file}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("file") == "favicon.svg" { // rounded, the design's small cut
			b, err := fs.ReadFile(dist, "icons/"+icon(w, r)+"-favicon.svg")
			if err != nil {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Header().Set("Cache-Control", "private, no-cache")
			w.Write(b)
			return
		}
		size := strings.TrimSuffix(r.PathValue("file"), ".png")
		switch size {
		case "16", "32", "120", "152", "167", "180", "192", "512", "1024":
		default:
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(dist, "icons/"+icon(w, r)+"-"+size+".png")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Write(b)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(p, "api/") {
			http.NotFound(w, r)
			return
		}
		if p != "" && p != "index.html" {
			if info, err := fs.Stat(dist, p); err == nil && !info.IsDir() {
				switch {
				case strings.HasPrefix(p, "assets/"):
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				case p == "sw.js":
					w.Header().Set("Cache-Control", "no-cache")
				default:
					w.Header().Set("Cache-Control", "public, max-age=86400")
				}
				files.ServeHTTP(w, r)
				return
			}
			if path.Ext(p) != "" { // a missing file, not an app route
				http.NotFound(w, r)
				return
			}
		}
		if index == nil {
			http.Error(w, "The Phon app has not been built (npm run build in web/).", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(index)
	})
}
