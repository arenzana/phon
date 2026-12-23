// SPDX-License-Identifier: AGPL-3.0-or-later

// Package audiolog logs one line per audio response: which file went out,
// the status, the range asked for and the bytes actually written, so a
// download (200, 206, 202 + Retry-After) can be followed in the server's
// log. It never logs query strings, cookies, tokens or URLs.
package audiolog

import (
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"phon/internal/wire"
)

// Writer wraps a ResponseWriter: it counts the body bytes written and keeps
// the status. It passes Flush and ReadFrom through, so http.ServeFile keeps
// its sendfile path and a growing copy is still flushed as it arrives.
type Writer struct {
	http.ResponseWriter
	status  int
	bytes   int64
	growing bool
}

// Wrap returns w wrapped for counting.
func Wrap(w http.ResponseWriter) *Writer { return &Writer{ResponseWriter: w} }

func (w *Writer) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *Writer) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// ReadFrom uses the underlying writer's ReadFrom when it has one (sendfile
// for a file), else a plain copy.
func (w *Writer) ReadFrom(r io.Reader) (int64, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	var n int64
	var err error
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		n, err = rf.ReadFrom(r)
	} else {
		n, err = io.Copy(writerOnly{w.ResponseWriter}, r)
	}
	w.bytes += n
	return n, err
}

// writerOnly hides any ReadFrom, so io.Copy does not loop back into it.
type writerOnly struct{ io.Writer }

func (w *Writer) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (w *Writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Status is the status sent (200 when the body was written without one,
// 0 when nothing was sent).
func (w *Writer) Status() int { return w.status }

// Bytes is the number of body bytes written.
func (w *Writer) Bytes() int64 { return w.bytes }

// MarkGrowing records that the response is served from a copy still
// arriving from the publisher. w may be any ResponseWriter: one that is not
// a *Writer is left alone.
func MarkGrowing(w http.ResponseWriter) {
	if lw, ok := w.(*Writer); ok {
		lw.growing = true
	}
}

// Entry is who asked for which episode, for Log.
type Entry struct {
	Episode, User int64
	// File names the file when the X-Phon-Audio header does not (edge).
	File  string
	Start time.Time
}

// Log writes the "audio response" line. log may be nil.
func Log(log *slog.Logger, w *Writer, r *http.Request, e Entry) {
	if log == nil {
		return
	}
	h := w.Header()
	file := e.File
	if file == "" {
		file = fileOf(h.Get(wire.Audio), w.growing, w.status)
	}
	attrs := []any{
		"episode", e.Episode,
		"user", e.User,
		"file", file,
		"method", r.Method,
		"status", w.status,
		"range", clip(r.Header.Get("Range")),
		"if_range", r.Header.Get("If-Range") != "",
		"bytes", w.bytes,
		"total", total(h, w.status),
		"growing", w.growing,
		"duration_ms", time.Since(e.Start).Milliseconds(),
	}
	if ra := h.Get("Retry-After"); ra != "" {
		attrs = append(attrs, "retry_after", clip(ra))
	}
	if r.Context().Err() != nil {
		attrs = append(attrs, "aborted", true) // the client went away first
	}
	log.Info("audio response", attrs...)
}

// fileOf names the file from X-Phon-Audio: original, rendition,
// stream-through (the growing copy, as a download), stream (a play passed
// through while the copy arrives), pending (202) or none (an error).
func fileOf(audio string, growing bool, status int) string {
	switch {
	case audio == "original" && growing:
		return "stream-through"
	case audio == "original":
		return "original"
	case strings.HasPrefix(audio, "rendition"):
		return "rendition"
	case audio == "stream":
		return "stream"
	case status == http.StatusAccepted:
		return "pending"
	}
	return "none"
}

// total is the file's full size from the response headers, -1 when unknown.
func total(h http.Header, status int) int64 {
	if cr := h.Get("Content-Range"); cr != "" {
		if i := strings.LastIndexByte(cr, '/'); i >= 0 {
			if n, err := strconv.ParseInt(cr[i+1:], 10, 64); err == nil {
				return n
			}
		}
		return -1
	}
	if status == http.StatusOK {
		if n, err := strconv.ParseInt(h.Get("Content-Length"), 10, 64); err == nil {
			return n
		}
	}
	return -1
}

// clip bounds a header value copied into the log.
func clip(s string) string {
	if len(s) > 64 {
		return s[:64]
	}
	return s
}
