// SPDX-License-Identifier: MIT

// vozd: an OpenAI-compatible speech-to-text endpoint for Phon, backed by
// Desert Ant Voz (and Who for speaker labels) running in vozworker.
//
//	GET  /healthz                    {"ok", "busy", "engine", "licensed"}
//	POST /v1/audio/transcriptions    multipart: file, [model], [language],
//	                                 [response_format], vocabulary (one term a
//	                                 line, at most 50), device_id (required)
//
// Before Voz, Desert Ant Ear names the spoken language. The language field is
// only a hint, used when Ear is unsure. Voz knows 25 European languages and
// turns any other into confident nonsense, so another language gets 422
// {"error": "voz does not transcribe ja", "language": "ja"} and the caller
// falls back.
//
//	POST /v1/audio/diarization       multipart: file, device_id (required)
//
// device_id is the end-user device a call serves: the Desert Ant server
// licence counts one licence per device and requires it on every call.
// One request runs at a time; others wait.
package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxVocab = 50

type worker struct {
	mu       sync.Mutex // one request at a time
	cmd      *exec.Cmd
	in       io.WriteCloser
	out      *bufio.Reader
	licensed bool
	langs    map[string]bool // what Voz transcribes
}

var (
	w    worker
	busy atomic.Bool
)

// start launches vozworker and waits for its ready line.
func (w *worker) start() error {
	r, wr, err := os.Pipe()
	if err != nil {
		return err
	}
	cmd := exec.Command("vozworker")
	cmd.Stdout = os.Stderr // the SDK's own output goes to the log
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = []*os.File{wr} // fd 3: replies
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	wr.Close()
	w.cmd, w.in, w.out = cmd, in, bufio.NewReaderSize(r, 1<<20)
	var ready struct {
		Ready    bool     `json:"ready"`
		Licensed bool     `json:"licensed"`
		Langs    []string `json:"voz_languages"`
	}
	line, err := w.out.ReadBytes('\n')
	if err != nil || json.Unmarshal(line, &ready) != nil || !ready.Ready {
		w.stop()
		return fmt.Errorf("vozworker did not start: %v", err)
	}
	w.licensed = ready.Licensed
	w.langs = map[string]bool{}
	for _, l := range ready.Langs {
		w.langs[l] = true
	}
	return nil
}

func (w *worker) stop() {
	if w.cmd != nil && w.cmd.Process != nil {
		w.cmd.Process.Kill()
		w.cmd.Wait()
	}
	w.cmd = nil
}

// call sends one request and reads its reply; a worker that died is started again.
func (w *worker) call(req map[string]any) (map[string]any, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	busy.Store(true)
	defer busy.Store(false)
	if w.cmd == nil {
		if err := w.start(); err != nil {
			return nil, err
		}
	}
	b, _ := json.Marshal(req)
	if _, err := w.in.Write(append(b, '\n')); err != nil {
		w.stop()
		return nil, fmt.Errorf("vozworker: %w", err)
	}
	line, err := w.out.ReadBytes('\n')
	if err != nil {
		w.stop()
		return nil, fmt.Errorf("vozworker stopped: %w", err)
	}
	var rep map[string]any
	if err := json.Unmarshal(line, &rep); err != nil {
		return nil, err
	}
	if ok, _ := rep["ok"].(bool); !ok {
		return nil, fmt.Errorf("%v", rep["error"])
	}
	return rep, nil
}

// decode turns any audio file into 16 kHz mono float32 for the worker.
func decode(ctx context.Context, src, dst string) error {
	cmd := exec.CommandContext(ctx, "ffmpeg", "-nostdin", "-v", "error", "-i", src, "-vn", "-ac", "1", "-ar", "16000", "-f", "f32le", dst)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("decode audio: %v %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func reply(rw http.ResponseWriter, code int, v any) {
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(code)
	json.NewEncoder(rw).Encode(v)
}

func fail(rw http.ResponseWriter, code int, msg string) {
	reply(rw, code, map[string]any{"error": map[string]string{"message": msg}})
}

// upload saves the multipart file and decodes it; the caller removes dir.
func upload(r *http.Request) (pcm, dir string, err error) {
	r.Body = http.MaxBytesReader(nil, r.Body, 2<<30) // an episode's audio: 2 GiB at most
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return "", "", fmt.Errorf("expected multipart/form-data: %v", err)
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		return "", "", errors.New("file is required")
	}
	defer f.Close()
	dir, err = os.MkdirTemp("", "vozd-")
	if err != nil {
		return "", "", err
	}
	src := filepath.Join(dir, "in")
	dst, err := os.Create(src)
	if err != nil {
		return "", dir, err
	}
	if _, err := io.Copy(dst, f); err != nil {
		dst.Close()
		return "", dir, err
	}
	dst.Close()
	pcm = filepath.Join(dir, "audio.f32")
	if err := decode(r.Context(), src, pcm); err != nil {
		return "", dir, err
	}
	os.Remove(src)
	return pcm, dir, nil
}

type word struct {
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

type segment struct {
	ID    int     `json:"id"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
	Words []word  `json:"words"`
}

// segments groups words: at pauses over a second, at a sentence end after
// eight words, or at thirty words.
func segments(ws []word) []segment {
	var out []segment
	var cur *segment
	for i, x := range ws {
		if cur == nil {
			out = append(out, segment{ID: len(out), Start: x.Start})
			cur = &out[len(out)-1]
		}
		cur.Words = append(cur.Words, x)
		cur.End = x.End
		last := i == len(ws)-1
		pause := !last && ws[i+1].Start-x.End > 1.0
		end := strings.HasSuffix(x.Word, ".") || strings.HasSuffix(x.Word, "?") || strings.HasSuffix(x.Word, "!")
		if last || pause || (end && len(cur.Words) >= 8) || len(cur.Words) >= 30 {
			parts := make([]string, len(cur.Words))
			for k, y := range cur.Words {
				parts[k] = y.Word
			}
			cur.Text = strings.Join(parts, " ")
			cur = nil
		}
	}
	return out
}

func vocabulary(r *http.Request) []string {
	var out []string
	seen := map[string]bool{}
	for _, v := range append(r.MultipartForm.Value["vocabulary"], r.MultipartForm.Value["vocabulary[]"]...) {
		for _, t := range strings.Split(v, "\n") {
			t = strings.TrimSpace(t)
			if t != "" && !seen[t] && len(out) < maxVocab {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func transcribe(rw http.ResponseWriter, r *http.Request) {
	start := time.Now()
	pcm, dir, err := upload(r)
	if dir != "" {
		defer os.RemoveAll(dir)
	}
	if err != nil {
		fail(rw, 400, err.Error())
		return
	}
	device := strings.TrimSpace(r.FormValue("device_id"))
	if device == "" {
		fail(rw, 400, "device_id is required: the end-user device this call serves")
		return
	}
	// The spoken language: Ear's answer, or the caller's hint when Ear is unsure.
	hint := strings.ToLower(strings.TrimSpace(r.FormValue("language")))
	if i := strings.IndexAny(hint, "-_"); i > 0 {
		hint = hint[:i]
	}
	lang, detected := hint, map[string]any{}
	if er, err := w.call(map[string]any{"op": "ear", "pcm": pcm, "device": device}); err != nil {
		log.Printf("ear failed, using the hint %q: %v", hint, err)
	} else {
		l, _ := er["language"].(string)
		ok, _ := er["reliable"].(bool)
		detected = map[string]any{"language": l, "confidence": er["confidence"], "reliable": ok, "candidates": er["candidates"]}
		if l != "" && (ok || hint == "") {
			lang = l
		}
	}
	w.mu.Lock()
	known := w.langs
	w.mu.Unlock()
	if lang != "" && len(known) > 0 && !known[lang] {
		reply(rw, 422, map[string]any{"error": "voz does not transcribe " + lang, "language": lang, "language_detected": detected})
		return
	}
	vocab := vocabulary(r)
	rep, err := w.call(map[string]any{"op": "voz", "pcm": pcm, "vocab": vocab, "device": device})
	if err != nil {
		log.Printf("transcribe failed: %v", err)
		fail(rw, 502, "voz: "+err.Error())
		return
	}
	var ws []word
	raw, _ := rep["words"].([]any)
	for _, x := range raw {
		m, _ := x.(map[string]any)
		t, _ := m["w"].(string)
		s, _ := m["s"].(float64)
		e, _ := m["e"].(float64)
		if t = strings.TrimSpace(t); t != "" {
			ws = append(ws, word{t, s, e})
		}
	}
	audio, _ := rep["audio_s"].(float64)
	log.Printf("transcribed audio=%.0fs took=%s vocab=%d words=%d", audio, time.Since(start).Round(time.Second), len(vocab), len(ws))
	text, _ := rep["text"].(string)
	if f := r.FormValue("response_format"); f == "text" {
		rw.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(rw, text)
		return
	}
	reply(rw, 200, map[string]any{"task": "transcribe", "language": lang, "language_detected": detected, "duration": audio,
		"text": text, "segments": segments(ws), "engine": "voz", "licensed": w.licensed})
}

func diarize(rw http.ResponseWriter, r *http.Request) {
	pcm, dir, err := upload(r)
	if dir != "" {
		defer os.RemoveAll(dir)
	}
	if err != nil {
		fail(rw, 400, err.Error())
		return
	}
	device := strings.TrimSpace(r.FormValue("device_id"))
	if device == "" {
		fail(rw, 400, "device_id is required: the end-user device this call serves")
		return
	}
	rep, err := w.call(map[string]any{"op": "who", "pcm": pcm, "device": device})
	if err != nil {
		log.Printf("diarize failed: %v", err)
		fail(rw, 502, "who: "+err.Error())
		return
	}
	type turn struct {
		Start   float64 `json:"start"`
		End     float64 `json:"end"`
		Speaker int     `json:"speaker"`
	}
	var turns []turn
	raw, _ := rep["turns"].([]any)
	for _, x := range raw {
		m, _ := x.(map[string]any)
		s, _ := m["s"].(float64)
		e, _ := m["e"].(float64)
		k, _ := m["spk"].(float64)
		turns = append(turns, turn{s, e, int(k)})
	}
	audio, _ := rep["audio_s"].(float64)
	reply(rw, 200, map[string]any{"duration": audio, "speakers": rep["speakers"], "turns": turns, "engine": "who"})
}

func main() {
	addr := os.Getenv("VOZD_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	token := strings.TrimSpace(os.Getenv("PHON_WORKER_TOKEN"))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(rw http.ResponseWriter, r *http.Request) {
		// Without the token: only whether it is up and busy, and that a
		// token is required (so Phon can say its token doesn't match).
		if !authorized(r, token) {
			reply(rw, 200, map[string]any{"ok": true, "busy": busy.Load(), "engine": "voz", "auth": "required"})
			return
		}
		reply(rw, 200, map[string]any{"ok": true, "busy": busy.Load(), "engine": "voz", "licensed": os.Getenv("DAL_API_KEY") != "",
			"licence_reachable": licenceReachable(), "key_last4": last4(os.Getenv("DAL_API_KEY"))})
	})
	mux.HandleFunc("POST /v1/audio/transcriptions", requireToken(token, transcribe))
	mux.HandleFunc("POST /v1/audio/diarization", requireToken(token, diarize))
	log.Printf("vozd listening on %s (%s)", addr, map[bool]string{true: "server key", false: "dev mode"}[os.Getenv("DAL_API_KEY") != ""])
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 30 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

// authorized: no token configured, or the request carries it as a bearer token.
func authorized(r *http.Request, token string) bool {
	if token == "" {
		return true
	}
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

// requireToken answers 401 unless the request is authorized (PHON_WORKER_TOKEN).
func requireToken(token string, h http.HandlerFunc) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		if !authorized(r, token) {
			rw.Header().Set("WWW-Authenticate", "Bearer")
			fail(rw, 401, "missing or wrong worker token (PHON_WORKER_TOKEN)")
			return
		}
		h(rw, r)
	}
}

// last4 is the end of the key, for the admin page; nothing of a short one.
func last4(k string) string {
	if len(k) < 12 {
		return ""
	}
	return k[len(k)-4:]
}

// licenceReachable says whether Desert Ant's licence server answers (any
// HTTP reply counts), checked at most every five minutes.
var lic struct {
	sync.Mutex
	at time.Time
	ok bool
}

func licenceReachable() bool {
	lic.Lock()
	defer lic.Unlock()
	if time.Since(lic.at) < 5*time.Minute {
		return lic.ok
	}
	c := &http.Client{Timeout: 4 * time.Second}
	res, err := c.Get("https://events.desertant.com/")
	if err == nil {
		res.Body.Close()
	}
	lic.at, lic.ok = time.Now(), err == nil
	return lic.ok
}
