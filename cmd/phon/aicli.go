// SPDX-License-Identifier: AGPL-3.0-or-later

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"phon/internal/ai"
	"phon/internal/store"
)

// aiCLI configures the server-wide AI settings from a shell on the server,
// the same settings /admin edits:
//
//	phon ai set-key <provider> [base_url]   the key is read from stdin (may be empty)
//	phon ai set-limit <micros>              monthly AI spend limit, millionths of a dollar
//	phon ai show
//
// Keys never go on the command line or into the environment, so they do not
// show up in a process list or shell history: pipe them in, for example
// `printf %s "$KEY" | phon ai set-key anthropic` (the key is read from stdin).
func aiCLI(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: phon ai set-key|set-limit|show|devices [YYYY-MM]|relabel EPISODE [EPISODE]|diarize --missing [--dry-run]|voices --missing [--dry-run]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	st, err := store.Open(dbPath(cfg.DataDir), cfg.MasterKey)
	if err != nil {
		return err
	}
	defer st.Close()
	switch args[0] {
	case "diarize":
		return diarizeCLI(st, args[1:], os.Stdout)
	case "voices":
		return voicesCLI(st, args[1:], os.Stdout)
	case "relabel":
		// Speaker labels and the chapters call again, for chosen episodes.
		for _, a := range args[1:] {
			id, err := strconv.ParseInt(a, 10, 64)
			if err != nil {
				return err
			}
			if err := ai.Relabel(st, id); err != nil {
				return err
			}
			fmt.Printf("episode %d: speaker labels and chapters call queued\n", id)
		}
		return nil
	case "devices":
		// The distinct end-user devices server Voz/Who calls carried in a
		// month: what the Desert Ant licence counts.
		month := time.Now().UTC().Format("2006-01")
		if len(args) > 1 {
			month = args[1]
		}
		ds, err := st.VozDevices(month)
		if err != nil {
			return err
		}
		fmt.Printf("%s: %d devices\n", month, len(ds))
		for _, d := range ds {
			fmt.Printf("  %-40s %5d calls  %s\n", d.Device, d.Calls, d.Why)
		}
		return nil
	case "set-key":
		if len(args) != 2 {
			return errors.New("usage: phon ai set-key anthropic < key")
		}
		b, err := io.ReadAll(bufio.NewReader(io.LimitReader(os.Stdin, 64<<10)))
		if err != nil {
			return err
		}
		if err := st.SetAIKey(args[1], strings.TrimSpace(string(b))); err != nil {
			return err
		}
		fmt.Printf("%s: saved\n", args[1])
	case "set-limit":
		if len(args) != 2 {
			return errors.New("usage: phon ai set-limit <micros>")
		}
		n, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		l, err := st.Limits()
		if err != nil {
			return err
		}
		l.AIMonthMicros = n
		if err := st.SetLimits(l); err != nil {
			return err
		}
		fmt.Printf("ai_month_micros: %d\n", n)
	case "show":
		keys, err := st.AIKeys()
		if err != nil {
			return err
		}
		for _, k := range keys {
			fmt.Printf("key   %+v\n", k)
		}
		for _, t := range []string{"transcribe", "chapters", "sponsors"} {
			fmt.Printf("model %+v\n", store.AIStack[t])
		}
		l, _ := st.Limits()
		spent, _ := st.AISpentThisMonth()
		fmt.Printf("limit ai_month_micros=%d, spent this month=%d\n", l.AIMonthMicros, spent)
		us, _ := st.AIUsageThisMonth(0)
		for _, u := range us {
			fmt.Printf("usage %+v\n", u)
		}
	default:
		return fmt.Errorf("unknown ai command %q", args[0])
	}
	return nil
}

// diarizeCLI queues speaker labels (Who) for every one of our own
// transcripts that has none, then the speaker names. Chapters, text and
// timings are kept (ai.Diarize). With --dry-run it only lists them.
//
//	phon ai diarize --missing [--dry-run]
func diarizeCLI(st *store.Store, args []string, out io.Writer) error {
	missing, dry := false, false
	for _, a := range args {
		switch a {
		case "--missing":
			missing = true
		case "--dry-run", "-n":
			dry = true
		default:
			return fmt.Errorf("unknown flag %q (usage: phon ai diarize --missing [--dry-run])", a)
		}
	}
	if !missing {
		return errors.New("usage: phon ai diarize --missing [--dry-run]")
	}
	xs, err := st.SpeakerlessTranscripts()
	if err != nil {
		return err
	}
	queued, skipped := 0, 0
	for _, x := range xs {
		action := "queued"
		switch {
		case !x.HasAudio:
			action, skipped = "skipped: no audio copy on the server", skipped+1
		case dry:
			action = "would queue"
		default:
			if err := ai.Diarize(st, x.EpisodeID); err != nil {
				return fmt.Errorf("episode %d: %w", x.EpisodeID, err)
			}
			queued++
		}
		fmt.Fprintf(out, "episode %-6d %-28.28s %-10.10s %6d KB  %s  reason: %s  -> %s\n",
			x.EpisodeID, x.Show, x.Engine, (x.Bytes+512)/1024,
			time.UnixMilli(x.CreatedAt).UTC().Format("2006-01-02"), x.Reason, action)
	}
	if dry {
		fmt.Fprintf(out, "%d transcripts without speaker labels (%d without audio); nothing queued (--dry-run)\n", len(xs), skipped)
		return nil
	}
	fmt.Fprintf(out, "%d transcripts without speaker labels: %d queued, %d skipped\n", len(xs), queued, skipped)
	return nil
}

// voicesCLI queues voice summaries (Parakeet) for every episode whose own
// transcript has speaker labels but none yet, so voice matching also works
// for episodes labelled before it existed. With --dry-run it only counts.
//
//	phon ai voices --missing [--dry-run]
func voicesCLI(st *store.Store, args []string, out io.Writer) error {
	missing, dry := false, false
	for _, a := range args {
		switch a {
		case "--missing":
			missing = true
		case "--dry-run", "-n":
			dry = true
		default:
			return fmt.Errorf("unknown flag %q (usage: phon ai voices --missing [--dry-run])", a)
		}
	}
	if !missing {
		return errors.New("usage: phon ai voices --missing [--dry-run]")
	}
	ids, err := st.VoicelessEpisodes()
	if err != nil {
		return err
	}
	if dry {
		fmt.Fprintf(out, "%d labelled episodes without voice summaries; nothing queued (--dry-run)\n", len(ids))
		return nil
	}
	for _, id := range ids {
		if err := ai.QueueVoices(st, id); err != nil {
			return fmt.Errorf("episode %d: %w", id, err)
		}
	}
	fmt.Fprintf(out, "%d labelled episodes without voice summaries: queued\n", len(ids))
	return nil
}
