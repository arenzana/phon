// SPDX-License-Identifier: AGPL-3.0-or-later

package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phon/internal/store"
)

// The client debug log (design notes: "Debug telemetry in the first deployed
// version"). Devices batch events here; admins read them as JSONL.

const (
	debugMaxBatch = 500
	debugMaxBody  = 512 << 10
	debugMaxData  = 4 << 10
)

func (s *Server) debugIngest(w http.ResponseWriter, r *http.Request, user int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, debugMaxBody)
	var in struct {
		Device string             `json:"device"`
		UA     string             `json:"ua"`
		Events []store.DebugEvent `json:"events"`
	}
	if err := readJSON(r, &in); err != nil {
		return err
	}
	if len(in.Events) > debugMaxBatch {
		in.Events = in.Events[:debugMaxBatch]
	}
	now := time.Now().UnixMilli()
	out := in.Events[:0]
	for _, e := range in.Events {
		e.Kind = truncate(e.Kind, 64)
		if e.Kind == "" {
			continue
		}
		// Client clocks drift; anything absurd gets the server's time.
		if e.At <= 0 || e.At > now+24*3600_000 || e.At < now-30*24*3600_000 {
			e.At = now
		}
		e.Device = truncate(in.Device, 64)
		e.UA = truncate(in.UA, 400)
		if len(e.Data) > debugMaxData || (len(e.Data) > 0 && !json.Valid(e.Data)) {
			e.Data = json.RawMessage(`{"truncated":true}`)
		} else if len(e.Data) > 0 {
			var buf bytes.Buffer
			if json.Compact(&buf, e.Data) == nil {
				e.Data = buf.Bytes()
			}
		}
		out = append(out, e)
	}
	if len(out) > 0 {
		if err := s.Store.AddDebugEvents(user, out); err != nil {
			return err
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"stored": len(out)})
	return nil
}

// adminDebugEvents streams the log as JSON Lines, oldest first.
// ?user=ID&since=<ms or duration like 2h>&kind=<prefix>&limit=N&download=1
func (s *Server) adminDebugEvents(w http.ResponseWriter, r *http.Request, _ int64) error {
	q := r.URL.Query()
	f := store.DebugFilter{Kind: q.Get("kind")}
	f.UserID, _ = strconv.ParseInt(q.Get("user"), 10, 64)
	f.Limit, _ = strconv.Atoi(q.Get("limit"))
	if v := q.Get("since"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			f.Since = time.Now().Add(-d).UnixMilli()
		} else if ms, err := strconv.ParseInt(v, 10, 64); err == nil {
			f.Since = ms
		} else {
			return bad("since: a time in ms or a duration like 2h")
		}
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if q.Get("download") != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="phon-debug-%s.jsonl"`, time.Now().UTC().Format("20060102-150405")))
	}
	enc := json.NewEncoder(w)
	return s.Store.DebugEvents(f, func(e store.DebugEvent) error { return enc.Encode(e) })
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
