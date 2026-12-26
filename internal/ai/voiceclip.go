// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// A voice summary needs at most a minute or so of each speaker, not the
// episode. voiceClip cuts just that speech out on this server and packs it
// into one small FLAC, so the request to Parakeet carries a few megabytes
// instead of the whole file. Uploading whole episodes over a slow link to
// the worker's machine used to take long enough that its health checks went
// unanswered and the workers showed as offline (transcription waited).

const (
	clipRate = 16000 // what Parakeet decodes to anyway
	clipGap  = 0.25  // seconds of silence between pieces
	clipPad  = 0.001 // spans reach this far into the silence, so rounding never shortens a piece
)

// voiceClip writes the spans' audio from path to dir/voices.flac, one span
// after another with a short silence between, and returns the file and the
// same spans on its timeline.
func voiceClip(ctx context.Context, ffmpeg, path, dir string, spans map[string][][2]float64) (string, map[string][][2]float64, error) {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	type piece struct {
		a, b int64 // samples on the episode
		sp   string
	}
	var want []piece
	for sp, xs := range spans {
		for _, x := range xs {
			a, b := int64(math.Round(x[0]*clipRate)), int64(math.Round(x[1]*clipRate))
			if a < 0 {
				a = 0
			}
			if b > a {
				want = append(want, piece{a, b, sp})
			}
		}
	}
	if len(want) == 0 {
		return "", nil, errors.New("ai: no speech to cut for voices")
	}
	sort.Slice(want, func(i, j int) bool {
		if want[i].a != want[j].a {
			return want[i].a < want[j].a
		}
		return want[i].sp < want[j].sp
	})

	out := filepath.Join(dir, "voices.flac")
	dec := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-i", path, "-vn",
		"-f", "s16le", "-ac", "1", "-ar", fmt.Sprint(clipRate), "pipe:1")
	src, err := dec.StdoutPipe()
	if err != nil {
		return "", nil, err
	}
	var decErr strings.Builder
	dec.Stderr = &limitWriter{w: &decErr, n: 2000}
	enc := exec.CommandContext(ctx, ffmpeg, "-nostdin", "-v", "error", "-y",
		"-f", "s16le", "-ac", "1", "-ar", fmt.Sprint(clipRate), "-i", "pipe:0", "-c:a", "flac", out)
	sink, err := enc.StdinPipe()
	if err != nil {
		return "", nil, err
	}
	var encErr strings.Builder
	enc.Stderr = &limitWriter{w: &encErr, n: 2000}
	if err := enc.Start(); err != nil {
		return "", nil, err
	}
	if err := dec.Start(); err != nil {
		sink.Close()
		enc.Wait()
		return "", nil, err
	}

	// Stream the decoded episode, keeping only samples a later piece still
	// needs (pieces of different speakers may overlap).
	w := bufio.NewWriterSize(sink, 1<<16)
	gap := make([]byte, int(clipGap*clipRate)*2)
	mapped := map[string][][2]float64{}
	var buf []byte // samples from bufAt on, 2 bytes each
	var bufAt, written int64
	r := bufio.NewReaderSize(src, 1<<16)
	chunk := make([]byte, clipRate*2*10)
	i := 0
	var werr error
	for i < len(want) && werr == nil {
		n, rerr := io.ReadFull(r, chunk)
		n -= n % 2
		buf = append(buf, chunk[:n]...)
		end := bufAt + int64(len(buf)/2)
		eof := rerr != nil
		for i < len(want) && (want[i].b <= end || eof) {
			p := want[i]
			lo, hi := max(p.a-bufAt, 0), min(p.b, end)-bufAt
			if hi-lo >= 1 {
				if written > 0 {
					_, werr = w.Write(gap)
					written += int64(len(gap) / 2)
				}
				if werr == nil {
					_, werr = w.Write(buf[lo*2 : hi*2])
				}
				start := float64(written) / clipRate
				written += hi - lo
				stop := float64(written) / clipRate
				mapped[p.sp] = append(mapped[p.sp], [2]float64{max(start-clipPad, 0), stop + clipPad})
			}
			i++
		}
		keep := end
		if i < len(want) {
			keep = want[i].a
			for _, q := range want[i:] {
				keep = min(keep, q.a)
			}
		}
		if cut := min(max(keep-bufAt, 0), int64(len(buf)/2)); cut > 0 {
			buf = append(buf[:0], buf[cut*2:]...)
			bufAt += cut
		}
		if eof {
			break
		}
	}
	if werr == nil {
		werr = w.Flush()
	}
	sink.Close()
	src.Close() // stops the decoder early when the last piece is in
	dec.Wait()
	encWait := enc.Wait()
	switch {
	case ctx.Err() != nil:
		return "", nil, ctx.Err()
	case written == 0:
		return "", nil, fmt.Errorf("ai: cut voices clip: no audio decoded: %s", strings.TrimSpace(decErr.String()))
	case werr != nil:
		return "", nil, fmt.Errorf("ai: cut voices clip: %v %s", werr, strings.TrimSpace(encErr.String()))
	case encWait != nil:
		return "", nil, fmt.Errorf("ai: encode voices clip: %v %s", encWait, strings.TrimSpace(encErr.String()))
	}
	return out, mapped, nil
}

// limitWriter keeps the first n bytes written to it.
type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n > 0 {
		k := min(len(p), l.n)
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}
