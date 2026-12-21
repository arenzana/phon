// SPDX-License-Identifier: AGPL-3.0-or-later

package clip

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os/exec"
	"strconv"
	"strings"
)

// FPS is the clips' frame rate.
const FPS = 24

func secs(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }

// fades soften the cut at both ends.
func fades(dur float64) string {
	out := min(0.3, dur/4)
	return fmt.Sprintf("afade=t=in:d=%s,afade=t=out:st=%s:d=%s", secs(min(0.15, dur/4)), secs(dur-out), secs(out))
}

func run(ctx context.Context, ffmpeg string, stdin io.Reader, args ...string) ([]byte, error) {
	base := []string{"-hide_banner", "-loglevel", "error"}
	if stdin == nil {
		base = append(base, "-nostdin")
	}
	cmd := exec.CommandContext(ctx, ffmpeg, append(base, args...)...)
	cmd.Stdin = stdin
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("ffmpeg: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	return out.Bytes(), nil
}

// Render writes the clip of audio (the stored original) described by c to
// out: an .mp4 for Square and Story, an .m4a with artPath (a JPEG, may be
// "") attached for Audio. It stops when ctx ends.
func Render(ctx context.Context, ffmpeg string, c *Card, audio, artPath, out string) error {
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	dur := c.End - c.Start
	if dur <= 0 {
		return errors.New("empty clip")
	}
	in := []string{"-ss", secs(c.Start), "-t", secs(dur), "-i", audio}
	if c.Format == Audio {
		args := append([]string{}, in...)
		if artPath != "" {
			args = append(args, "-i", artPath, "-map", "0:a:0", "-map", "1:v:0", "-c:v", "copy", "-disposition:v:0", "attached_pic")
		} else {
			args = append(args, "-map", "0:a:0")
		}
		args = append(args, "-af", fades(dur), "-c:a", "aac", "-b:a", "160k", "-movflags", "+faststart",
			"-metadata", "title="+c.Title, "-metadata", "artist="+c.Show, "-f", "ipod", "-y", out)
		_, err := run(ctx, ffmpeg, nil, args...)
		return err
	}
	// The clip's own envelope for the waveform.
	pcm, err := run(ctx, ffmpeg, nil, append(append([]string{}, in...), "-ac", "1", "-ar", "4000", "-f", "s16le", "pipe:1")...)
	if err != nil {
		return err
	}
	if c.Peaks = envelope(pcm, 240); c.Peaks == nil {
		return errors.New("no audio in that part")
	}
	c.prepare()
	w, h := c.size()
	pr, pw := io.Pipe()
	go func() {
		bw := bufio.NewWriterSize(pw, 1<<20)
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		n := int(dur*FPS + 0.5)
		for i := range n {
			if ctx.Err() != nil {
				pw.CloseWithError(ctx.Err())
				return
			}
			c.frame(img, float64(i)/FPS)
			if _, err := bw.Write(img.Pix); err != nil {
				pw.CloseWithError(err)
				return
			}
		}
		pw.CloseWithError(bw.Flush())
	}()
	args := []string{"-f", "rawvideo", "-pix_fmt", "rgba", "-s", fmt.Sprintf("%dx%d", w, h), "-framerate", strconv.Itoa(FPS), "-i", "pipe:0"}
	args = append(args, in...)
	args = append(args, "-map", "0:v:0", "-map", "1:a:0", "-af", fades(dur),
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-pix_fmt", "yuv420p", "-threads", "4",
		"-c:a", "aac", "-b:a", "160k", "-shortest", "-movflags", "+faststart",
		"-metadata", "title="+c.Title, "-metadata", "artist="+c.Show, "-y", out)
	_, err = run(ctx, ffmpeg, pr, args...)
	pr.Close()
	return err
}
