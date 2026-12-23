// SPDX-License-Identifier: AGPL-3.0-or-later

// Phon: a self-hosted podcast player. This is the server.
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"phon/internal/envx"
	"phon/internal/push/relayclient"
	"phon/internal/sharecard"
	"phon/internal/ua"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"phon/internal/ai"
	"phon/internal/api"
	"phon/internal/appreview"
	"phon/internal/auth"
	"phon/internal/clip"
	"phon/internal/dai"
	"phon/internal/details"
	"phon/internal/events"
	"phon/internal/feed"
	"phon/internal/jobs"
	"phon/internal/media"
	"phon/internal/podping"
	"phon/internal/poller"
	"phon/internal/push"
	"phon/internal/render"
	"phon/internal/safehttp"
	"phon/internal/search"
	"phon/internal/store"
	"phon/internal/wire"
	"phon/web"
)

// Version, Commit and Date are set at build time (-ldflags -X main.Version=…).
// A plain `go build` or `go install` falls back to the module's build info.
var (
	Version = "dev"
	Commit  = ""
	Date    = ""
)

func init() {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	// A tagged module version only; a pseudo-version (v0.0.0-date-commit) is a development build.
	if Version == "dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" && !strings.HasPrefix(bi.Main.Version, "v0.0.0-") && !strings.Contains(bi.Main.Version, "+dirty") {
		Version = bi.Main.Version
	}
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			if Commit == "" && len(s.Value) >= 7 {
				Commit = s.Value[:7]
			}
		case "vcs.time":
			if Date == "" {
				Date = s.Value
			}
		}
	}
}

type config struct {
	Addr, DataDir, Origin, SetupToken string
	// RPID is the WebAuthn relying party id passkeys are bound to (default:
	// the origin's host). RelatedOrigins are other addresses the same server
	// answers on, such as the old one after a domain move.
	RPID                     string
	RelatedOrigins           []string
	MasterKey                []byte
	InsecureCookies, Podping bool
	IndexKey, IndexSecret    string
	RNNoiseModel             string
	VAPID                    push.Keys
	// APNs for the native app (token-based .p8 key); all optional.
	APNsKey                        []byte
	APNsKeyID, APNsTeam, APNsTopic string
	// The push relay, used when there is no APNs key.
	PushRelay                                  bool
	PushRelayURL, PushRelayID, PushRelaySecret string
	// AudioWorkers and AnalysisWorkers: renders and analyses run at once for
	// backlog work (one more of each is kept for plays).
	AudioWorkers, AnalysisWorkers int
	// UnfollowedMedia: what housekeeping does with the media files of shows
	// nobody has followed for a week: off | dry-run (log only) | on.
	UnfollowedMedia string
	// LegacyRenditions: what housekeeping does with renditions other than
	// the standard one (the sound redesign): off | dry-run (log only) | on.
	LegacyRenditions string
}

// defaultWorkers is the backlog workers for renders and for analyses when
// not configured: half the CPUs, at least 1 and at most 4 (each ffmpeg run
// uses about one core). A 4-vCPU VPS gets 2, a 24-core server 4.
func defaultWorkers(cpus int) int { return min(4, max(1, cpus/2)) }

// workersEnv reads a worker count: a whole number from 1 to 64, or the default.
func workersEnv(name string, def int) (int, error) {
	v := strings.TrimSpace(envx.Get(name))
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 64 {
		return 0, fmt.Errorf("%s must be a whole number from 1 to 64, not %q", name, v)
	}
	return n, nil
}

func env(k, def string) string {
	if v := envx.Get(k); v != "" {
		return v
	}
	return def
}

func loadConfig() (config, error) {
	// The speech services of the compose stack; override for other setups.
	if v, ok := envx.Lookup("PHON_VOZ_URL"); ok {
		store.VozURL = v
	}
	if v, ok := envx.Lookup("PHON_PARAKEET_URL"); ok {
		store.ParakeetURL = v
	}
	store.WorkerToken = strings.TrimSpace(envx.Get("PHON_WORKER_TOKEN"))
	c := config{
		Addr:             env("PHON_ADDR", ":8080"),
		DataDir:          env("PHON_DATA", "./data"),
		Origin:           strings.TrimRight(env("PHON_ORIGIN", "http://localhost:8080"), "/"),
		SetupToken:       envx.Get("PHON_SETUP_TOKEN"),
		Podping:          env("PHON_PODPING", "on") != "off",
		IndexKey:         os.Getenv("PODCASTINDEX_KEY"),
		IndexSecret:      os.Getenv("PODCASTINDEX_SECRET"),
		RNNoiseModel:     envx.Get("PHON_RNNOISE_MODEL"),
		VAPID:            push.Keys{Public: envx.Get("PHON_VAPID_PUBLIC"), Private: envx.Get("PHON_VAPID_PRIVATE")},
		APNsKey:          []byte(strings.ReplaceAll(envx.Get("PHON_APNS_KEY"), `\n`, "\n")),
		APNsKeyID:        envx.Get("PHON_APNS_KEY_ID"),
		APNsTeam:         env("PHON_APNS_TEAM_ID", "76L847LW9X"),
		APNsTopic:        env("PHON_APNS_TOPIC", "fm.phon.app"),
		PushRelay:        env("PHON_PUSH_RELAY", "on") != "off",
		PushRelayURL:     strings.TrimRight(env("PHON_PUSH_RELAY_URL", relayclient.DefaultBaseURL), "/"),
		PushRelayID:      envx.Get("PHON_PUSH_RELAY_ID"),
		PushRelaySecret:  envx.Get("PHON_PUSH_RELAY_SECRET"),
		UnfollowedMedia:  strings.ToLower(strings.TrimSpace(env("PHON_UNFOLLOWED_MEDIA", media.UnfollowedDryRun))),
		LegacyRenditions: strings.ToLower(strings.TrimSpace(env("PHON_LEGACY_RENDITIONS", media.LegacyDryRun))),
	}
	switch c.UnfollowedMedia {
	case media.UnfollowedOff, media.UnfollowedDryRun, media.UnfollowedOn:
	default:
		return c, fmt.Errorf("PHON_UNFOLLOWED_MEDIA must be off, dry-run or on, not %q", c.UnfollowedMedia)
	}
	switch c.LegacyRenditions {
	case media.LegacyOff, media.LegacyDryRun, media.LegacyOn:
	default:
		return c, fmt.Errorf("PHON_LEGACY_RENDITIONS must be off, dry-run or on, not %q", c.LegacyRenditions)
	}
	if f := envx.Get("PHON_APNS_KEY_FILE"); f != "" && len(c.APNsKey) == 0 {
		b, err := os.ReadFile(f)
		if err != nil {
			return c, fmt.Errorf("PHON_APNS_KEY_FILE: %v", err)
		}
		c.APNsKey = b
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(envx.Get("PHON_MASTER_KEY")))
	if err != nil || len(key) != 32 {
		return c, errors.New("PHON_MASTER_KEY must be 32 random bytes in base64: run `phon init` (or openssl rand -base64 32) and keep it with your backups")
	}
	c.MasterKey = key
	u, err := url.Parse(c.Origin)
	if err != nil || u.Hostname() == "" {
		return c, errors.New("PHON_ORIGIN must be the address people use, such as https://phon.example.org")
	}
	// Browsers send Origin lowercased and without a default port: compare
	// in that form, or every POST and passkey check fails.
	c.Origin = normalOrigin(u)
	u, _ = url.Parse(c.Origin)
	c.InsecureCookies = u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
	if u.Scheme != "https" && !c.InsecureCookies {
		return c, errors.New("PHON_ORIGIN must be https (passkeys need it), or http://localhost for development")
	}
	// Domain moves (docs/SELF-HOSTING.md): keep PHON_RP_ID at the name the
	// passkeys were made on and list the other address in
	// PHON_RELATED_ORIGINS; /.well-known/webauthn lists them all.
	c.RPID = strings.ToLower(strings.TrimSpace(env("PHON_RP_ID", u.Hostname())))
	for _, o := range strings.Split(envx.Get("PHON_RELATED_ORIGINS"), ",") {
		o = strings.TrimRight(strings.TrimSpace(o), "/")
		if o == "" {
			continue
		}
		ou, err := url.Parse(o)
		if err != nil || ou.Scheme != "https" || ou.Hostname() == "" || ou.Path != "" {
			return c, fmt.Errorf("PHON_RELATED_ORIGINS: %q must be an https origin such as https://old.example.org", o)
		}
		if o = normalOrigin(ou); o != c.Origin {
			c.RelatedOrigins = append(c.RelatedOrigins, o)
		}
	}
	proxies, err := auth.ParseTrustedProxies(env("PHON_TRUSTED_PROXIES", ""))
	if err != nil {
		return c, err
	}
	auth.SetTrustedProxies(proxies)
	if c.AudioWorkers, err = workersEnv("PHON_AUDIO_WORKERS", defaultWorkers(runtime.NumCPU())); err != nil {
		return c, err
	}
	if c.AnalysisWorkers, err = workersEnv("PHON_ANALYSIS_WORKERS", defaultWorkers(runtime.NumCPU())); err != nil {
		return c, err
	}
	if c.RPID != u.Hostname() && !strings.HasSuffix(u.Hostname(), "."+c.RPID) && !containsHost(c.RelatedOrigins, c.RPID) {
		return c, fmt.Errorf("PHON_RP_ID %q is not %s or a parent of it: add https://%s to PHON_RELATED_ORIGINS (the passkeys' original address must still reach this server)", c.RPID, u.Hostname(), c.RPID)
	}
	return c, nil
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(os.Args) > 1 && os.Args[1] == "init" {
		// First run of a self-hosted server: prints the secrets a new server
		// needs, ready for a .env file next to compose.yaml.
		if err := initCLI(); err != nil {
			log.Error("init", "err", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "vapid-keys" {
		// Prints a new key pair; keep it with your other secrets.
		k, err := push.GenerateKeys()
		if err != nil {
			log.Error("vapid-keys", "err", err)
			os.Exit(1)
		}
		fmt.Printf("PHON_VAPID_PUBLIC=%s\nPHON_VAPID_PRIVATE=%s\n", k.Public, k.Private)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		if err := backupCLI(os.Args[2:]); err != nil {
			log.Error("backup", "err", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "push" {
		if err := pushCLI(os.Args[2:]); err != nil {
			log.Error("push", "err", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "auth" {
		if err := authCLI(os.Args[2:]); err != nil {
			log.Error("auth", "err", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "ai" {
		if err := aiCLI(os.Args[2:]); err != nil {
			log.Error("ai", "err", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "chapters" {
		if err := chaptersCLI(os.Args[2:]); err != nil {
			log.Error("chapters", "err", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "dev-seed" {
		if err := devSeed(os.Args[2:]); err != nil {
			log.Error("dev-seed", "err", err)
			os.Exit(1)
		}
		return
	}
	if err := run(log); err != nil {
		log.Error("phon stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o750); err != nil {
		return err
	}
	dbFile, renamed, err := migrateDBName(cfg.DataDir)
	if err != nil {
		log.Warn("could not rename wilco.db to phon.db; using the old name", "err", err)
	} else if renamed {
		log.Info("database renamed", "from", oldDBName, "to", dbName)
	}
	st, err := store.Open(dbFile, cfg.MasterKey)
	if err != nil {
		return err
	}
	defer st.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ua.Set(Version, cfg.Origin) // publishers see this server's address
	authSvc, err := auth.New(auth.Config{RPID: cfg.RPID, RPDisplayName: "Phon", Origins: append([]string{cfg.Origin}, cfg.RelatedOrigins...),
		SetupToken: cfg.SetupToken, InsecureCookies: cfg.InsecureCookies, Logger: log}, st.Auth())
	if err != nil {
		return err
	}

	hub := events.NewHub()
	runner := jobs.New(st, log)
	// Everything fetched on a user's say-so goes through a client that
	// refuses private and loopback addresses.
	// PHON_DEV_ALLOW_PRIVATE_FEEDS=1 lets a development server (origin
	// http://localhost only) fetch feeds, chapters, transcripts, artwork and
	// audio from loopback and private addresses, for local fixture feeds.
	// Ignored on any other origin.
	allowPrivate := cfg.InsecureCookies && env("PHON_DEV_ALLOW_PRIVATE_FEEDS", "") == "1"
	if allowPrivate {
		log.Warn("development: fetching from private and loopback addresses is allowed")
	}
	fetchClient := safehttp.NewClient(safehttp.Options{Timeout: 60 * time.Second, AllowPrivate: allowPrivate})
	downloadClient := safehttp.NewClient(safehttp.Options{Timeout: 30 * time.Minute, MaxRedirects: safehttp.MediaRedirects, AllowPrivate: allowPrivate})

	med := &media.Manager{Store: st, Jobs: runner, Renderer: &render.Renderer{RNNoiseModel: cfg.RNNoiseModel, Log: log},
		Client: downloadClient, Dir: filepath.Join(cfg.DataDir, "media"), Log: log, Changed: hub.Notify,
		AudioWorkers: cfg.AudioWorkers, AnalysisWorkers: cfg.AnalysisWorkers,
		AudioReady: func(u, e int64, state, key string) {
			hub.NotifyAudio(u, events.Audio{EpisodeID: e, State: state, Key: key})
		}}
	if err := med.Init(); err != nil {
		return err
	}
	med.Register()
	{
		audio, _ := runner.Workers(media.JobAudio)
		analysis, _ := runner.Workers(media.JobAnalysis)
		log.Info("media workers", "audio", audio, "analysis", analysis, "kept_for_play", 1)
	}
	st.EpisodeChanged = hub.Notify
	// Live player updates: every stored piece of an episode, download
	// progress and failures reach everyone who has the episode or its show.
	episodeEvent := func(e events.Episode) {
		if users, err := st.EpisodeListeners(e.EpisodeID); err == nil && len(users) > 0 {
			hub.NotifyEpisode(users, e)
		}
	}
	st.EpisodeEvent = func(ep int64, what string) { episodeEvent(events.Episode{EpisodeID: ep, What: what}) }
	med.Progress = func(ep int64, done float64) {
		p := math.Round(min(max(done, 0), 1)*100) / 100
		episodeEvent(events.Episode{EpisodeID: ep, What: events.WhatDownload, Progress: &p})
	}
	failedStep := map[string]string{"audio": "render", "analysis": "analysis", "ai.transcribe": "transcript",
		"ai.speakers": "speakers", "ai.chapters": "chapters", "ai.sponsors": "ads", "dai": "ads"}
	runner.FailedForGood = func(kind string, payload []byte, _ error) {
		step, ok := failedStep[kind]
		var p struct {
			Episode int64 `json:"episode"`
		}
		if !ok || json.Unmarshal(payload, &p) != nil || p.Episode == 0 {
			return
		}
		episodeEvent(events.Episode{EpisodeID: p.Episode, What: events.WhatFailed, Step: step})
	}
	go st.BackfillProfanity()
	// Dynamically inserted ads: detected once Phon's copy is stored.
	adFinder := &dai.Manager{Store: st, Jobs: runner, Client: downloadClient, TmpDir: filepath.Join(cfg.DataDir, "media", "tmp"),
		FFmpeg: med.Renderer.FFmpeg, Log: log, Changed: hub.Notify}
	adFinder.Register()
	// AI roles (transcription, sponsor reads, chapters), as configured in /admin.
	aiJobs := &ai.Manager{Store: st, Jobs: runner, FFmpeg: med.Renderer.FFmpeg, Log: log, Changed: hub.Notify}
	aiJobs.Register()
	med.AssetReady = func(episodeID int64) {
		adFinder.Queue(episodeID)
		aiJobs.Queue(episodeID)
	}
	// The App Review demo account (opt-in: an admin sets it up in /admin).
	demo := &appreview.Manager{Store: st, Log: log, Changed: hub.Notify}
	var lastDry, lastLegacy struct {
		n int
		b int64
	}
	runner.Handle("housekeeping", 1, 5*time.Minute, func(ctx context.Context, _ json.RawMessage) error {
		demo.ResetIfDue(time.Now())
		if n, b := med.PruneUnneeded(); n > 0 {
			log.Info("housekeeping: removed audio nobody needs", "episodes", n, "freed_bytes", b)
		}
		if n, b := med.PruneUnfollowed(cfg.UnfollowedMedia); cfg.UnfollowedMedia == media.UnfollowedOn && n > 0 {
			log.Info("housekeeping: removed media of shows nobody follows", "episodes", n, "freed_bytes", b)
		} else if cfg.UnfollowedMedia == media.UnfollowedDryRun && (n != lastDry.n || b != lastDry.b) {
			lastDry.n, lastDry.b = n, b // logged when it changes, not every five minutes
			log.Info("housekeeping: dry run: would remove media of shows nobody follows", "episodes", n, "bytes", b)
		}
		if n, b := med.PruneLegacyRenditions(cfg.LegacyRenditions); cfg.LegacyRenditions == media.LegacyOn && n > 0 {
			log.Info("housekeeping: removed legacy renditions", "renditions", n, "freed_bytes", b)
		} else if cfg.LegacyRenditions == media.LegacyDryRun && (n != lastLegacy.n || b != lastLegacy.b) {
			lastLegacy.n, lastLegacy.b = n, b // logged when it changes, not every five minutes
			log.Info("housekeeping: dry run: would remove legacy renditions", "renditions", n, "bytes", b)
		}
		med.Prune()
		if r, a := med.PruneStale(); r+a > 0 {
			log.Info("housekeeping: removed stale files", "renditions", r, "artwork", a)
		}
		if err := st.PruneGrowth(); err != nil {
			log.Warn("housekeeping: pruning old rows", "err", err)
		}
		adFinder.Backfill()
		st.PruneJobs(time.Now().Add(-14 * 24 * time.Hour))
		st.PruneDebugEvents(time.Now().Add(-14 * 24 * time.Hour))
		return authSvc.PurgeExpired(ctx)
	})

	det := &details.Manager{Store: st, Jobs: runner, Client: fetchClient, Log: log}
	det.Register()

	// Web Push and APNs are optional: without keys there are simply no notifications.
	var notifier *push.Notifier
	pushKey := ""
	useRelay := len(cfg.APNsKey) == 0 && cfg.PushRelay
	if cfg.VAPID.Private != "" || len(cfg.APNsKey) > 0 || useRelay {
		notifier = &push.Notifier{Store: st, Log: log}
	}
	if cfg.VAPID.Private != "" {
		sender, err := push.NewSender(cfg.VAPID, cfg.Origin, safehttp.NewClient(safehttp.Options{Timeout: 20 * time.Second}))
		if err != nil {
			return err
		}
		notifier.Sender = sender
		pushKey = sender.PublicKey()
	}
	if len(cfg.APNsKey) > 0 {
		a, err := push.NewAPNs(cfg.APNsKey, cfg.APNsKeyID, cfg.APNsTeam, cfg.APNsTopic, nil)
		if err != nil {
			return err
		}
		notifier.APNs = a
		hub.OnChange = notifier.Changed // silent pushes so the app syncs in the background
	}
	pushVia := "none"
	switch {
	case len(cfg.APNsKey) > 0:
		pushVia = "direct"
	case useRelay:
		r, err := startRelay(ctx, st, log, cfg)
		if err != nil {
			return err
		}
		notifier.Relay = r
		hub.OnChange = notifier.Changed
		pushVia = "relay"
	}
	aiJobs.EdgeOffer = notifier.EdgeOffer // nil-safe: without APNs, devices list offers themselves

	pol := &poller.Poller{Store: st, Fetcher: &feed.Fetcher{Client: fetchClient}, Log: log, Changed: hub.Notify}
	// A new episode (Podping announcement or poll). What is prepared ahead
	// depends on how often this person plays the show (design notes: Learned
	// listening): "always" (or sent to the Queue) gets the full pipeline at
	// once, so it is done before they open the app; "usually" gets download
	// and render only, with AI once it is queued. With too few episodes to
	// judge (a new person or a new follow) and for the show's newest episode
	// it is downloaded and analysed anyway, so the first tap plays at once;
	// only "never" (or a learned skip of an older episode) waits until it is
	// queued or played. The publisher's own transcript and chapters are
	// fetched for every new episode: that is cheap.
	pol.Delivered = func(d store.Delivered) {
		notifier.NewEpisode(d.UserID, d.EpisodeID)
		med.PaletteFor(0, d.EpisodeID)
		det.EnsureAt(d.EpisodeID, details.PrioNew)
		ahead, err := st.PrepareAhead(d.UserID, d.EpisodeID)
		if err != nil {
			log.Error("prepare level", "episode", d.EpisodeID, "err", err)
		}
		level := ahead.Level
		if d.State == "queued" && level < store.LevelAlways {
			level = store.LevelAlways // queued: it will be played
		}
		if level == store.LevelNone {
			return
		}
		st.SetPrepared(d.UserID, d.EpisodeID, level)
		if err := med.PrepareAt(d.UserID, d.EpisodeID, aheadPrio(level, ahead.Reason)); err != nil {
			log.Error("prepare audio", "episode", d.EpisodeID, "err", err)
		}
		if level == store.LevelAlways {
			st.NoteAIDevice(d.EpisodeID, d.UserID, "", "") // prepared ahead: their primary device
			aiJobs.Queue(d.EpisodeID)                      // with the copy already stored; else when it arrives
		}
	}
	pol.NewEpisodes = func(showID int64, _ []int64) { med.PaletteFor(showID, 0) }
	demo.FetchNow = pol.FetchNow
	demo.Queued = func(userID, episodeID int64) {
		if err := med.PrepareAt(userID, episodeID, media.PrioNew); err != nil {
			log.Error("prepare audio", "episode", episodeID, "err", err)
		}
	}

	dir := &search.Searcher{IndexKey: cfg.IndexKey, IndexSecret: cfg.IndexSecret}
	var trending func(context.Context, string, string, int) ([]search.Result, error)
	var lookup func(context.Context, string, string) (*search.Result, error)
	if cfg.IndexKey != "" {
		trending, lookup = dir.Trending, dir.Feed
	}
	srv := &api.Server{
		UnfollowedMedia: cfg.UnfollowedMedia,
		LegacyRenditions: func() (string, []store.LegacyRendition, error) {
			l, err := med.LegacyRenditions(100000)
			return cfg.LegacyRenditions, l, err
		},
		Store: st, Hub: hub, Log: log,
		UserID: func(r *http.Request) (int64, bool) {
			u, ok := auth.UserFrom(r.Context())
			return u.ID, ok
		},
		IsAdmin: func(r *http.Request) bool {
			u, ok := auth.UserFrom(r.Context())
			return ok && u.IsAdmin
		},
		FetchNow: pol.FetchNow,
		WakeJobs: runner.Wake,
		ParseOPML: func(r io.Reader) ([]api.Outline, error) {
			outlines, err := feed.ParseOPML(r)
			out := make([]api.Outline, len(outlines))
			for i, o := range outlines {
				out[i] = api.Outline{Title: o.Title, FeedURL: o.FeedURL}
			}
			return out, err
		},
		Details:  det.Ensure,
		Comments: func(r *http.Request, id int64) (any, error) { return det.Comments(r.Context(), id) },
		Queued: func(userID, episodeID int64, device string) {
			med.PaletteFor(0, episodeID)
			det.Ensure(episodeID)
			aiJobs.QueueFor(userID, episodeID, ai.PrioQueued, device, store.DeviceQueued) // older episodes get AI only once someone queues them
			// Queued means it will be played soon: ahead of backlog work.
			if err := med.PrepareAt(userID, episodeID, media.PrioNew); err != nil {
				log.Error("prepare audio", "episode", episodeID, "err", err)
			}
		},
		// A new follow: its newest episode is downloaded and analysed now
		// (unless the show is on Never), so the first tap plays at once. A
		// show not fetched yet gets it from its first fetch (Delivered).
		Subscribed: func(userID, showID int64) {
			ep, ok, err := st.NewestToPrepare(userID, showID)
			if err != nil {
				log.Error("prepare newest on subscribe", "show", showID, "err", err)
			}
			if !ok {
				return
			}
			st.SetPrepared(userID, ep, store.LevelUsually) // raises only: an episode prepared in full stays so
			if err := med.PrepareAt(userID, ep, media.PrioNew); err != nil {
				log.Error("prepare audio", "episode", ep, "err", err)
			}
		},
		AudioChanged: func(userID, showID int64) {
			q, err := st.Queue(userID)
			if err != nil {
				return
			}
			for _, e := range q {
				if showID == 0 || e.ShowID == showID {
					if err := med.Prepare(userID, e.ID, false); err != nil {
						log.Warn("prepare audio after a settings change", "episode", e.ID, "err", err)
					}
				}
			}
		},
		Audio:   med.Serve,
		Art:     med.ServeArt,
		ArtFile: med.Art,
		Origin:  cfg.Origin,
		Remote:  med.ServeRemote,
		FetchFeed: func(ctx context.Context, u string) (*feed.Feed, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("User-Agent", ua.String())
			res, err := med.Client.Do(req)
			if err != nil {
				return nil, err
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("status %d", res.StatusCode)
			}
			return feed.Parse(io.LimitReader(res.Body, 20<<20))
		},
		PushKey: pushKey,
		PushTest: func(user int64) int {
			return notifier.Send(context.Background(), user, push.Message{Title: "Phon", Body: "Notifications are on", URL: "/", Tag: "test", Kind: "test"})
		},
		AudioStatus: func(u, e int64, onDevice bool, device string, background bool) (any, error) {
			aiJobs.QueueFor(u, e, ai.PrioPlay, device, store.DevicePlayed) // being played: older episodes get AI now
			return med.InfoAt(u, e, onDevice, background)
		},
		AudioRetry: func(u, e int64, onDevice bool) (any, error) { return med.Retry(u, e, onDevice) },
		Analysis: func(u, e int64, playing bool) (any, error) {
			a, err := med.AnalysisOf(u, e, playing)
			if a == nil || err != nil {
				return nil, err // an untyped nil: not ready
			}
			return a, nil
		},
		AIMonth: func() (int64, int64, bool) {
			spent, projected := aiJobs.Projection()
			return spent, projected, aiJobs.PrefetchAI()
		},
		Edge: aiJobs,
		Clip: (&clip.Maker{Store: st, Art: med.Art, FFmpeg: med.Renderer.FFmpeg,
			Fetch: func(u, e int64) { med.QueueAnalysis(u, e, media.PrioPlay) }}).Make,
		Speech: aiJobs.SpeechStatus, // cached worker probes: an offline worker never stalls the page
		AITest: func(ctx context.Context, provider, baseURL, key string) any {
			// An admin-typed address: through safehttp, so it can't reach this host's private network.
			return ai.TestProvider(ctx, safehttp.NewClient(safehttp.Options{Timeout: 30 * time.Second}), provider, baseURL, key)
		},
		Search: func(r *http.Request, q string) (any, error) {
			return dir.Podcasts(r.Context(), q, 25)
		},
		Trending:   trending,
		LookupFeed: lookup,
		Info: func() map[string]any {
			return map[string]any{
				"version":   Version,
				"commit":    Commit,
				"built":     Date,
				"api_level": api.Level,
				"features":  api.Features,
				"podping":   cfg.Podping,
				// Feeds are checked on an adaptive schedule; these are its tiers.
				"feed_check": map[string]any{
					"active_minutes":         20, // published in the last two weeks
					"recent_minutes":         30, // published in the last 36 hours
					"quiet_minutes":          60, // published in the last two months
					"dormant_hours":          4,  // published in the last year
					"podping_backstop_hours": 3,  // announced through Podping: polled only as a backstop
					"complete_days":          7,  // finished shows
					"summary":                "Every 20 to 30 minutes for active shows, hourly to daily for quieter ones; Podping shows update on announcement",
				},
				"podcast_index": cfg.IndexKey != "",
				"web_push":      pushKey != "",
				"apns":          pushVia != "none",
				"push_via":      pushVia,
			}
		},
		PushStatus: func(ctx context.Context) map[string]any {
			out := map[string]any{"via": pushVia}
			if notifier != nil && notifier.Relay != nil {
				out["relay"] = notifier.Relay.Status(ctx)
			}
			return out
		},
		AppReviewSetup: func() (any, error) { return demo.Setup() },
		IsDemo:         demo.IsDemo,
		ResetDemo:      func() error { _, err := demo.Reset(); return err },
	}

	mux := http.NewServeMux()
	authSvc.Routes(mux)
	srv.RenderShareCard = renderShareCard
	if m, _ := fs.Glob(web.Dist(), "assets/fraunces-latin-wght-normal-*.woff2"); len(m) > 0 {
		srv.SerifFont = "/" + m[0] // the share page's serif, from the app's own files
	}
	apiMux := http.NewServeMux()
	srv.Routes(apiMux)
	authed := sameSite(append([]string{cfg.Origin}, cfg.RelatedOrigins...), authSvc.Require(apiMux))
	mux.Handle("/api/", authed)
	// Share links: public, no session, no cookies (internal/api/shares.go).
	mux.HandleFunc("GET /api/shares/{id}", srv.ShareJSON)
	mux.Handle("GET /api/shares/preview.png", authed)
	mux.HandleFunc("GET /s/{id}", srv.SharePage)
	mux.HandleFunc("GET /s/{id}/art.jpg", srv.ShareArt)
	mux.HandleFunc("GET /og/{file}", srv.ShareImage)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "ok %s\n", Version)
	})
	mux.HandleFunc("GET /privacy", api.Privacy(st.OperatorName))
	webRoutes(mux, st, authSvc, append([]string{cfg.Origin}, cfg.RelatedOrigins...))

	go runner.Run(ctx)
	go pol.Run(ctx)
	go every(ctx, time.Minute, func() { aiJobs.Poll(ctx); aiJobs.EdgeSweep() })
	// "Latest" models: Anthropic's list once a day, a canary before a switch.
	go aiJobs.RunModels(ctx)
	go every(ctx, time.Hour, func() {
		runner.Enqueue("housekeeping", struct{}{}, store.JobOptions{Dedupe: "housekeeping", MaxAttempts: 1})
	})
	if cfg.Podping {
		go runPodping(ctx, st, pol, log)
	}

	server := &http.Server{Addr: cfg.Addr, Handler: securityHeaders(mux, strings.HasPrefix(cfg.Origin, "https://")), ReadHeaderTimeout: 15 * time.Second,
		// Requests see the stop signal: open event streams return at once
		// instead of holding Shutdown for its whole timeout.
		BaseContext: func(net.Listener) context.Context { return ctx }}
	errc := make(chan error, 1)
	go func() { errc <- server.ListenAndServe() }()
	log.Info("phon listening", "addr", cfg.Addr, "origin", cfg.Origin, "version", Version, "podping", cfg.Podping,
		"podcast_index", cfg.IndexKey != "", "push", pushKey != "", "apns", len(cfg.APNsKey) > 0, "push_via", pushVia, "first_user_setup", cfg.SetupToken != "")
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shut); err != nil {
		log.Warn("shutdown: closing the connections still open", "err", err)
		server.Close()
	}
	return nil
}

func every(ctx context.Context, d time.Duration, fn func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		fn()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// runPodping follows Podping announcements, keeping its place across restarts.
func runPodping(ctx context.Context, st *store.Store, pol *poller.Poller, log *slog.Logger) {
	l := &podping.Listener{Log: log}
	if v, _ := st.GetKV("podping.block"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			l.Start = n + 1
		}
	}
	var last time.Time
	l.OnBlock = func(n int64) {
		if time.Since(last) > 30*time.Second { // a few lost blocks after a crash only cost a poll
			last = time.Now()
			st.SetKV("podping.block", strconv.FormatInt(n, 10))
		}
	}
	events := make(chan podping.Event, 4096)
	go func() {
		for ev := range events {
			pol.Podping(ev)
		}
	}()
	l.Run(ctx, func(ev podping.Event) {
		select {
		case events <- ev:
		default: // never hold up the listener; polling covers a dropped ping
		}
	})
}

// sameSite refuses state-changing requests that do not come from the app
// itself: a foreign Origin is rejected, and the X-Phon header (X-Wilco before the rename; which a
// cross-site form cannot set) is required.
func sameSite(origins []string, next http.Handler) http.Handler {
	ok := map[string]bool{}
	for _, o := range origins {
		ok[o] = true
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			o := r.Header.Get("Origin")
			// navigator.sendBeacon cannot set headers: the debug log's last
			// batch (sent as the page goes away) is accepted on our own Origin
			// alone. It only appends to the caller's own debug events.
			beacon := r.Method == http.MethodPost && r.URL.Path == "/api/debug/events" && ok[o]
			if (o != "" && !ok[o]) || (wire.Get(r.Header, wire.CSRF) == "" && !beacon) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				io.WriteString(w, `{"error":"request refused"}`)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// contentSecurityPolicy allows only Phon's own origin. Artwork is served
// through /api/art, but img-src also takes https: and data: for artwork a
// client shows straight from the publisher. style-src-attr allows the inline
// style attributes the SolidJS templates use; <style> elements and scripts
// must come from Phon itself. media-src takes data: for the moment of
// silence the player plays inside a tap to unlock audio on iOS (player.ts). A page may set its own, stricter policy
// (the privacy page does).
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; " +
	"img-src 'self' https: data:; media-src 'self' data:; connect-src 'self'; font-src 'self'; worker-src 'self'; manifest-src 'self'; " +
	"object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// permissionsPolicy turns off browser features Phon never uses. Passkeys
// (publickey-credentials-get/create) stay allowed for Phon's own origin.
const permissionsPolicy = "camera=(), microphone=(), geolocation=(), payment=(), usb=(), serial=(), bluetooth=(), " +
	"hid=(), midi=(), display-capture=(), " +
	"publickey-credentials-get=(self), publickey-credentials-create=(self)"

// securityHeaders sets the headers above on every response. Over HTTPS the
// policy also upgrades http:// URLs (publisher artwork in search results,
// mostly) to https:// before they are checked against img-src.
func securityHeaders(next http.Handler, https bool) http.Handler {
	csp := contentSecurityPolicy
	if https {
		csp += "; upgrade-insecure-requests"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer") // stricter than strict-origin-when-cross-origin: nothing leaves
		h.Set("Permissions-Policy", permissionsPolicy)
		h.Set("X-Frame-Options", "DENY")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		next.ServeHTTP(w, r)
	})
}

// containsHost reports whether one of the origins has the host name.
func containsHost(origins []string, host string) bool {
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Hostname() == host {
			return true
		}
	}
	return false
}

// normalOrigin is u as a browser sends it in Origin: scheme and host
// lowercased, no default port, no path.
func normalOrigin(u *url.URL) string {
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// renderShareCard draws a share card (internal/sharecard) from the API's
// public-only card data.
func renderShareCard(c api.ShareCard, format string, dark bool) ([]byte, error) {
	f := map[string]sharecard.Format{api.ShareOG: sharecard.OG, api.ShareSquare: sharecard.Square, api.ShareStory: sharecard.Story}[format]
	card := sharecard.Card{Kind: c.Kind, Title: c.Title, Show: c.Show, Meta: c.Meta, Kicker: c.Kicker,
		Duration: c.Duration, Start: c.Start, End: c.End, Quote: c.Quote, Speaker: c.Speaker, Attrib: c.Attrib}
	if c.ArtPath != "" {
		if fh, err := os.Open(c.ArtPath); err == nil {
			if img, _, err := image.Decode(fh); err == nil {
				card.Art = img
			}
			fh.Close()
		}
	}
	if len(c.Peaks) > 0 {
		card.Peaks = make([]float32, len(c.Peaks))
		for i, p := range c.Peaks {
			card.Peaks[i] = float32(p)
		}
	}
	return sharecard.Render(card, f, dark)
}

// aheadPrio is the job priority of audio prepared ahead for a delivered
// episode. Everything that will be played (queued, Always, a learned share of
// 80% or more) and the first episodes of a new follow (no history yet: the
// person just chose the show and is most likely to try it now) run at
// PrioNew. A learned "usually" and the newest episode of a show the person
// mostly skips run at PrioBacklog: likely enough to fetch, not enough to
// make sure things wait behind them. Either way it runs within minutes of
// the poll, long before a tap hours later, which jumps to PrioPlay.
func aheadPrio(level int, reason string) int {
	if level >= store.LevelAlways || reason == store.ReasonLearning {
		return media.PrioNew
	}
	return media.PrioBacklog
}
