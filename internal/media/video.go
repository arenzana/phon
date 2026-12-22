// SPDX-License-Identifier: AGPL-3.0-or-later

package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"phon/internal/jobs"
	"phon/internal/store"
)

// maxVideoBytes caps a video enclosure (a video-only feed). Only its sound
// is kept, so this is download size, not storage.
const maxVideoBytes = 8 << 30

// finishVideo turns a downloaded video into Phon's copy: its first audio
// track in an .m4a (copied when it is AAC, else encoded), so playback,
// downloads, transcripts, chapters and peaks all run on the sound alone.
// The video is deleted. Listeners who were streaming the video while it
// arrived keep their open file until they stop.
func (m *Manager) finishVideo(ctx context.Context, f *fill, src store.EpisodeAudio) error {
	tmp := f.final + ".m4a.part"
	defer os.Remove(tmp)
	ffmpeg := m.Renderer.FFmpeg
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	extract := func(codec ...string) error {
		args := append([]string{"-hide_banner", "-loglevel", "error", "-nostdin", "-i", f.part, "-map", "0:a:0", "-vn", "-sn", "-dn"}, codec...)
		args = append(args, "-movflags", "+faststart", "-f", "ipod", "-y", tmp)
		out, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	}
	if err := extract("-c:a", "copy"); err != nil {
		if err := extract("-c:a", "aac", "-b:a", "160k"); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return jobs.Permanent(fmt.Errorf("the video from %s has no usable sound: %v", src.Host, err))
		}
	}
	dur, err := m.Renderer.Duration(ctx, tmp)
	if err != nil || dur <= 0 {
		return jobs.Permanent(fmt.Errorf("the video from %s has no usable sound", src.Host))
	}
	file, err := os.Open(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, err := io.Copy(h, file)
	file.Close()
	if err != nil {
		return err
	}
	a := store.Asset{EpisodeID: f.episode, Path: f.final, Bytes: n, SHA256: hex.EncodeToString(h.Sum(nil)), ContentType: "audio/mp4", Token: newToken(), Duration: dur}
	// Swap under the lock, as the audio path does: from here new listeners
	// get the sound file, with its own type and length.
	f.mu.Lock()
	err = os.Rename(tmp, f.final)
	if err == nil {
		os.Remove(f.part)
		f.written, f.total, f.ctype = n, n, a.ContentType
	}
	f.mu.Unlock()
	if err != nil {
		return err
	}
	if m.Log != nil {
		m.Log.Info("video: kept the sound", "episode", f.episode, "host", src.Host, "bytes", n)
	}
	return m.keep(f, a)
}
