package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"clit/internal/local"
	"clit/internal/runner"
	"clit/internal/stats"
	"github.com/spf13/pflag"
)

// File locations, credentials and scheduling are local to the caller.
type statsOptions struct {
	db, start, end, archive string
	backfill                string
	interval                time.Duration
	query                   stats.TGStatQuery
}

func (o *statsOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&o.db, "db", "", "SQLite archive path (default stats.sqlite in this profile)")
	f.DurationVar(&o.interval, "interval", 24*time.Hour, "Statistics poll interval (1h for backfill or the list, 24h for serve CHAT, minimum 1s)")
	f.StringVar(&o.backfill, "backfill", "", "Backfill one tracked channel while serving the tracking list")
	f.StringVar(&o.archive, "archive", stats.Stats, "Per-channel mode (stats by default, content adds posts, full adds media files)")
	f.StringVar(&o.start, "start-date", "", "First day for a live TGStat import (YYYY-MM-DD, inclusive)")
	f.StringVar(&o.end, "end-date", "", "Last day for a live TGStat import (YYYY-MM-DD, inclusive)")
	f.StringVar(&o.query.Metric, "metric", "both", "Live TGStat data to import (subscribers, views or both)")
}

func (o *statsOptions) validate(r runner.Request, f *pflag.FlagSet) error {
	if o.interval < time.Second {
		return errors.New("--interval must be at least 1s")
	}
	if strings.ContainsRune(o.db, 0) || o.db != "" && strings.TrimSpace(o.db) == "" {
		return errors.New("invalid --db path")
	}
	if r.Timeout <= 0 || r.Timeout > 5*time.Minute {
		return errors.New("timeout must be positive and at most 5m")
	}
	if r.Op == "stats backfill" {
		o.backfill = r.Target
	} else if o.backfill != "" && r.Target != "" {
		return errors.New("use stats serve --backfill CHAT to serve the list or stats backfill CHAT for one channel")
	}
	if o.backfill != "" && !runner.ValidChannelTarget(o.backfill) {
		return errors.New("expected a tracked channel username or signed ID")
	}
	if (r.Op == "stats backfill" || r.Op == "stats serve" && r.Target == "") && !f.Changed("interval") {
		o.interval = time.Hour
	}
	if !stats.ValidMode(o.archive) {
		return errors.New("--archive must be stats, content or full")
	}
	switch r.Op {
	case "stats track", "stats update", "stats untrack", "stats import-tgstat":
		if !runner.ValidChannelTarget(r.Target) {
			return errors.New("expected a channel username or signed ID")
		}
	}
	if r.Op != "stats import-tgstat" {
		return nil
	}
	if r.File != "" {
		if !strings.HasPrefix(r.Target, "-") || o.start != "" || o.end != "" || f.Changed("metric") {
			return errors.New("use --file with a signed chat ID and no date or metric flags")
		}
		return nil
	}
	if strings.HasPrefix(r.Target, "-") {
		return errors.New("use a public username for a live TGStat import")
	}
	if !oneOf(o.query.Metric, "subscribers views both") {
		return errors.New("--metric must be subscribers, views or both")
	}
	q := &o.query
	q.Username = r.Target
	var err error
	q.Start, err = time.Parse(time.DateOnly, o.start)
	if err != nil || q.Start.Unix() <= 0 {
		return errors.New("provide a valid --start-date YYYY-MM-DD")
	}
	q.End, err = time.Parse(time.DateOnly, o.end)
	if err != nil || q.End.Before(q.Start) {
		return errors.New("provide --end-date YYYY-MM-DD on or after --start-date")
	}
	return nil
}

func (opt options) runStats(ctx context.Context, p local.Profile, enc *json.Encoder) error {
	r, o := opt.request, opt.stats
	if r.DryRun {
		if r.Op == "stats import-tgstat" {
			method := " from file"
			if r.File == "" {
				method = fmt.Sprintf(" %s from %s through %s", o.query.Metric, o.start, o.end)
			}
			return enc.Encode(runner.Result{OK: true, Preview: r.Op + " " + r.Target + method})
		}
		preview := strings.TrimSpace(r.Op + " " + r.Target)
		switch r.Op {
		case "stats backfill":
			preview += " until caught up, poll statistics every " + o.interval.String()
		case "stats serve":
			if r.Target == "" {
				preview += " tracked channels"
			}
			preview += " every " + o.interval.String()
			if o.backfill != "" {
				preview += " and backfill " + o.backfill
			}
		case "stats track", "stats update":
			preview += " archive " + o.archive
		}
		return enc.Encode(runner.Result{OK: true, Preview: preview})
	}
	if r.Op == "stats import-tgstat" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.Timeout)
		defer cancel()
		chat, points, err := opt.tgstatInput(ctx)
		if err != nil {
			return err
		}
		db, path, err := o.open(ctx, p, false)
		if err != nil {
			return err
		}
		defer db.Close()
		if err := db.SaveTGStat(ctx, chat, points, time.Now()); err != nil {
			return err
		}
		return enc.Encode(statsEvent{Result: runner.Result{OK: true, Action: r.Op, Chat: chat}, DB: path, Source: "tgstat", DailyPoints: len(points)})
	}
	if r.Op == "stats status" || r.Op == "stats list" {
		db, path, err := o.open(ctx, p, true)
		if r.Op == "stats list" && errors.Is(err, os.ErrNotExist) {
			return enc.Encode(map[string]any{"ok": true, "db": path, "channels": []stats.Tracking{}})
		}
		if err != nil {
			return err
		}
		defer db.Close()
		if r.Op == "stats list" {
			list, err := db.List(ctx)
			if err != nil {
				return err
			}
			return enc.Encode(map[string]any{"ok": true, "db": path, "channels": list})
		}
		coverage, err := db.Coverage(ctx)
		if err != nil {
			return err
		}
		progress, err := db.Progress(ctx)
		if err != nil {
			return err
		}
		return enc.Encode(map[string]any{"ok": true, "db": path, "coverage": coverage, "progress": progress})
	}
	if r.Op == "stats update" || r.Op == "stats untrack" {
		if _, err := os.Lstat(o.path(p)); errors.Is(err, os.ErrNotExist) {
			return stats.ErrNotTracked
		}
		db, path, err := o.open(ctx, p, false)
		if err != nil {
			return err
		}
		defer db.Close()
		var t stats.Tracking
		if r.Op == "stats untrack" {
			t, err = db.Untrack(ctx, r.Target)
		} else {
			t, err = db.Update(ctx, r.Target, o.archive)
		}
		if err != nil {
			return err
		}
		if err := (collector{db: db, path: path}).cleanParts(ctx); err != nil {
			return err
		}
		return trackingResult(enc, r.Op, path, t)
	}
	if o.backfill != "" {
		// Reject an unknown selection before a writable open could create
		// or upgrade an unrelated database.
		db, _, err := o.open(ctx, p, true)
		if errors.Is(err, os.ErrNotExist) {
			return stats.ErrNotTracked
		}
		if err != nil {
			return err
		}
		tracked, err := db.Lookup(ctx, o.backfill)
		db.Close()
		if err != nil {
			return err
		}
		o.backfill = strconv.FormatInt(tracked.Chat, 10)
	}
	status, err := p.Status(ctx)
	if err != nil {
		return err
	}
	if status.Account == 0 {
		return errors.New("profile is not signed in, run clit login")
	}
	var chat int64
	var name string
	if r.Op == "stats track" {
		inspect := r
		inspect.Op = "channel inspect"
		res, err := p.Call(ctx, inspect)
		if err != nil {
			return err
		}
		if !res.OK {
			return errors.New(res.Error)
		}
		if res.Channel == nil || res.Channel.Kind != "channel" {
			return errors.New("tracking requires a broadcast channel")
		}
		chat, name = res.Chat, res.Channel.Username
		if !strings.HasPrefix(r.Target, "-") {
			name = r.Target
		}
	}
	db, path, err := o.open(ctx, p, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if r.Op == "stats track" {
		t, err := db.Track(ctx, chat, name, o.archive)
		if err != nil {
			return err
		}
		return trackingResult(enc, r.Op, path, t)
	}
	return collectStats(ctx, r, o, db, path, p.Call, enc)
}

func trackingResult(enc *json.Encoder, op, path string, t stats.Tracking) error {
	return enc.Encode(struct {
		OK     bool   `json:"ok"`
		Action string `json:"action"`
		DB     string `json:"db"`
		stats.Tracking
	}{true, op, path, t})
}

func (o statsOptions) path(p local.Profile) string {
	if o.db != "" {
		return o.db
	}
	return filepath.Join(p.Dir, "stats.sqlite")
}

func (o statsOptions) open(ctx context.Context, p local.Profile, readOnly bool) (*stats.Store, string, error) {
	if o.db == "" && !readOnly {
		if err := os.MkdirAll(p.Dir, 0700); err != nil {
			return nil, "", err
		}
	}
	path, err := filepath.Abs(o.path(p))
	if err != nil {
		return nil, "", err
	}
	db, err := stats.Open(ctx, path, readOnly)
	return db, path, err
}

func (opt options) tgstatInput(ctx context.Context) (int64, []runner.DailyStat, error) {
	if opt.request.File == "" {
		return stats.FetchTGStat(ctx, opt.stats.query, os.Getenv("TGSTAT_TOKEN"))
	}
	f, err := os.Open(opt.request.File)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	chat, err := strconv.ParseInt(opt.request.Target, 10, 64)
	if err != nil {
		return 0, nil, err
	}
	points, err := stats.ReadTGStat(f)
	return chat, points, err
}

type statsEvent struct {
	runner.Result
	DB          string   `json:"db"`
	Source      string   `json:"source"`
	Archive     string   `json:"archive,omitempty"`
	Files       int      `json:"files,omitempty"`
	FileSize    int64    `json:"file_size,omitempty"`
	Before      int      `json:"before_id,omitempty"`
	DailyPoints int      `json:"daily_points"`
	PostSamples int      `json:"post_samples,omitempty"`
	Unavailable []string `json:"unavailable,omitempty"`
	NextIn      string   `json:"next_in,omitempty"`
}

type statsFetch func(context.Context, runner.Request) (runner.Result, error)
