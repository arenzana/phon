// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// openAIUploadLimit is OpenAI's own limit on one transcription upload. A local
// OpenAI-compatible service (Parakeet) takes the whole episode: it cuts the
// audio by voice activity itself.
const openAIUploadLimit = 25 << 20

// isOpenAI reports whether a base URL is OpenAI's hosted API (paid, upload limit).
func isOpenAI(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return baseURL == "" || (err == nil && strings.HasSuffix(u.Hostname(), "openai.com"))
}

// sttMicrosPerSecond is what a hosted model charges per audio second; a local
// endpoint costs nothing.
func sttMicrosPerSecond(baseURL, model string) int64 {
	if !isOpenAI(baseURL) {
		return 0
	}
	return 100 // whisper-1: $0.006 a minute
}

// transcribeFile posts an audio file to an OpenAI-compatible
// /audio/transcriptions endpoint and returns timed segments.
// sttExtra is what Voz takes beyond the OpenAI fields (others ignore it):
// the feed's names as vocabulary, and the end-user device the call serves
// (Desert Ant's server licence requires it on every call).
type sttExtra struct {
	Vocab  []string
	Device string
}

// maxVocab is how many feed terms Voz gets (the evaluation's cap).
const maxVocab = 50

// errLanguage: the speech service does not transcribe the spoken language
// (Voz knows 25 European languages; Ear named another).
type errLanguage struct{ Lang string }

func (e errLanguage) Error() string { return "ai: the speech service does not transcribe " + e.Lang }

// sttOut is a transcription: timed segments, the audio length and the
// spoken language the service heard ("" when it does not say).
type sttOut struct {
	Segs     []Segment
	Duration float64
	Language string
}

func transcribeFile(ctx context.Context, hc *http.Client, ffmpeg, baseURL, key, model, language, path string, x sttExtra) (sttOut, error) {
	segs, dur, lang, err := transcribeFile1(ctx, hc, ffmpeg, baseURL, key, model, language, path, x)
	return sttOut{segs, dur, lang}, err
}

func transcribeFile1(ctx context.Context, hc *http.Client, ffmpeg, baseURL, key, model, language, path string, x sttExtra) ([]Segment, float64, string, error) {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	st, err := os.Stat(path)
	if err != nil {
		return nil, 0, "", err
	}
	if isOpenAI(baseURL) && st.Size() > openAIUploadLimit {
		// Mono speech at 24 kb/s keeps two and a half hours under the limit.
		dir, err := os.MkdirTemp("", "phon-stt-")
		if err != nil {
			return nil, 0, "", err
		}
		defer os.RemoveAll(dir)
		small := filepath.Join(dir, "audio.mp3")
		cmd := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", path, "-vn", "-ac", "1", "-ar", "16000", "-b:a", "24k", small)
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, 0, "", fmt.Errorf("ai: shrink audio for upload: %v %s", err, bytes.TrimSpace(out))
		}
		path = small
		if st, err = os.Stat(path); err != nil {
			return nil, 0, "", err
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, "", err
	}
	defer f.Close()

	// The multipart body is streamed with a known length: the episode is
	// never read into memory, and the server can tell how much is coming.
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	fields := [][2]string{{"model", model}, {"response_format", "verbose_json"}, {"timestamp_granularities[]", "segment"}}
	if language != "" {
		fields = append(fields, [2]string{"language", language})
	}
	if len(x.Vocab) > maxVocab {
		x.Vocab = x.Vocab[:maxVocab]
	}
	if len(x.Vocab) > 0 {
		fields = append(fields, [2]string{"vocabulary", strings.Join(x.Vocab, "\n")})
	}
	if x.Device != "" {
		fields = append(fields, [2]string{"device_id", x.Device})
	}
	for _, kv := range fields {
		mw.WriteField(kv[0], kv[1])
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+filepath.Base(path)+`"`)
	h.Set("Content-Type", "application/octet-stream")
	if _, err := mw.CreatePart(h); err != nil {
		return nil, 0, "", err
	}
	tail := "\r\n--" + mw.Boundary() + "--\r\n"
	body := io.MultiReader(bytes.NewReader(head.Bytes()), f, strings.NewReader(tail))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/audio/transcriptions", body)
	if err != nil {
		return nil, 0, "", err
	}
	req.ContentLength = int64(head.Len()) + st.Size() + int64(len(tail))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	start := time.Now()
	res, err := hc.Do(req)
	if err != nil {
		return nil, 0, "", transportErr(ctx, fmt.Errorf("transcription request: %w", err))
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, 0, "", transportErr(ctx, fmt.Errorf("transcription reply: %w", err))
	}
	if unreachableStatus(res.StatusCode) {
		return nil, 0, "", errUnreachable{err: fmt.Errorf("transcription: HTTP %d", res.StatusCode), status: res.StatusCode}
	}
	if res.StatusCode == http.StatusUnprocessableEntity {
		var e struct {
			Language string `json:"language"`
		}
		if json.Unmarshal(b, &e) == nil && e.Language != "" {
			return nil, 0, e.Language, errLanguage{e.Language}
		}
	}
	if res.StatusCode != http.StatusOK {
		return nil, 0, "", fmt.Errorf("ai: transcription: HTTP %d: %s", res.StatusCode, bytes.TrimSpace(b[:min(len(b), 300)]))
	}
	var v struct {
		Duration float64   `json:"duration"`
		Segments []Segment `json:"segments"`
		Language string    `json:"language"`
		Detected *struct {
			Language string `json:"language"`
		} `json:"language_detected"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, 0, "", fmt.Errorf("ai: transcription reply: %w", err)
	}
	// Only a service that detects (Voz with Ear) says what it heard; others
	// echo the hint.
	lang := ""
	if v.Detected != nil {
		lang = v.Language
	}
	if len(v.Segments) == 0 {
		return nil, v.Duration, lang, fmt.Errorf("ai: transcription has no timed segments (took %s)", time.Since(start).Round(time.Second))
	}
	return v.Segments, v.Duration, lang, nil
}

// Turn is a stretch of one speaker, from Who.
type Turn struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Speaker int     `json:"speaker"`
}

// errNoDiarization: the speech service has no speaker labels (Parakeet).
var errNoDiarization = errors.New("ai: the speech service has no speaker labels")

// diarizeFile asks the speech service (Voz's /audio/diarization, Who) who
// speaks when.
func diarizeFile(ctx context.Context, hc *http.Client, baseURL, key, device, path string) ([]Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	var head bytes.Buffer
	mw := multipart.NewWriter(&head)
	mw.WriteField("device_id", device)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+filepath.Base(path)+`"`)
	h.Set("Content-Type", "application/octet-stream")
	if _, err := mw.CreatePart(h); err != nil {
		return nil, err
	}
	tail := "\r\n--" + mw.Boundary() + "--\r\n"
	body := io.MultiReader(bytes.NewReader(head.Bytes()), f, strings.NewReader(tail))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(baseURL, "/")+"/audio/diarization", body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(head.Len()) + st.Size() + int64(len(tail))
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := hc.Do(req)
	if err != nil {
		return nil, transportErr(ctx, fmt.Errorf("diarization request: %w", err))
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return nil, transportErr(ctx, fmt.Errorf("diarization reply: %w", err))
	}
	if unreachableStatus(res.StatusCode) {
		return nil, errUnreachable{err: fmt.Errorf("diarization: HTTP %d", res.StatusCode), status: res.StatusCode}
	}
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed || res.StatusCode == http.StatusNotImplemented {
		return nil, errNoDiarization
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ai: diarization: HTTP %d: %s", res.StatusCode, bytes.TrimSpace(b[:min(len(b), 300)]))
	}
	var v struct {
		Turns []Turn `json:"turns"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("ai: diarization reply: %w", err)
	}
	return v.Turns, nil
}
