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

// File locations, credentials and scheduling are local to the caller. The
// daemon handles just one bounded Telegram read per collection.
type statsOptions struct {
	db, start, end string
	interval       time.Duration
	query          stats.TGStatQuery
}

func (o *statsOptions) flags(f *pflag.FlagSet) {
	f.StringVar(&o.db, "db", "", "SQLite archive path (default stats.sqlite in this profile)")
	f.DurationVar(&o.interval, "interval", 24*time.Hour, "Wait between successful collections (default 24h, minimum 1s)")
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
	if r.Op != "stats import-tgstat" {
		return nil
	}
	if r.Timeout <= 0 || r.Timeout > 5*time.Minute {
		return errors.New("timeout must be positive and at most 5m")
	}
	if !runner.ValidChannelTarget(r.Target) {
		return errors.New("expected a channel username or signed ID")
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
		res := runner.Execute(ctx, nil, nil, r)
		if r.Op == "stats serve" {
			res.Preview += " every " + o.interval.String()
		}
		return enc.Encode(res)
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
	if r.Op == "stats status" {
		db, path, err := o.open(ctx, p, true)
		if err != nil {
			return err
		}
		defer db.Close()
		coverage, err := db.Coverage(ctx)
		if err != nil {
			return err
		}
		return enc.Encode(map[string]any{"ok": true, "db": path, "coverage": coverage})
	}
	status, err := p.Status(ctx)
	if err != nil {
		return err
	}
	if status.Account == 0 {
		return errors.New("profile is not signed in, run clit login")
	}
	db, path, err := o.open(ctx, p, false)
	if err != nil {
		return err
	}
	defer db.Close()
	return collectStats(ctx, r, o.interval, db, path, p.Call, enc)
}

func (o statsOptions) open(ctx context.Context, p local.Profile, readOnly bool) (*stats.Store, string, error) {
	path := o.db
	if path == "" {
		if !readOnly {
			if err := os.MkdirAll(p.Dir, 0700); err != nil {
				return nil, "", err
			}
		}
		path = filepath.Join(p.Dir, "stats.sqlite")
	}
	path, err := filepath.Abs(path)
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
	DailyPoints int      `json:"daily_points"`
	PostSamples int      `json:"post_samples,omitempty"`
	Unavailable []string `json:"unavailable,omitempty"`
	NextIn      string   `json:"next_in,omitempty"`
}

type statsFetch func(context.Context, runner.Request) (runner.Result, error)

// Each cycle releases the profile before writing SQLite or waiting. Link a
// running collector to its first signed ID, even if a username changes hands.
func collectStats(ctx context.Context, r runner.Request, interval time.Duration, db *stats.Store, path string, fetch statsFetch, enc *json.Encoder) error {
	serve := r.Op == "stats serve"
	backoff := time.Minute
	var pinned int64
	for ctx.Err() == nil {
		res, err := fetch(ctx, r)
		if ctx.Err() != nil {
			return nil
		}
		e := statsEvent{Result: res, DB: path, Source: "telegram"}
		e.Action = r.Op
		e.Stats = nil // the detailed response goes to SQLite, never to the log
		if err == nil && !res.OK {
			err = errors.New(res.Error)
		}
		if err == nil && pinned != 0 && pinned != res.Chat {
			err = errors.New("channel identity changed")
		}
		at := time.Now()
		if err == nil {
			e.Step = "save statistics"
			err = db.SaveTelegram(ctx, res.Chat, res.Stats, at)
		}
		if ctx.Err() != nil {
			return nil
		}
		delay := interval
		if err != nil {
			if !serve {
				return err
			}
			e.OK, e.Error = false, err.Error()
			delay = max(backoff, time.Duration(res.RetryAfter)*time.Second)
			backoff = min(backoff*2, time.Hour, max(interval, time.Minute))
		} else {
			e.Step = ""
			e.DailyPoints, e.PostSamples, e.Unavailable = len(res.Stats.Daily), len(res.Stats.Posts), res.Stats.Unavailable
			pinned = res.Chat
			r.Target = strconv.FormatInt(pinned, 10)
			backoff = time.Minute
		}
		if serve {
			e.NextIn = delay.String()
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
		if !serve {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay):
		}
	}
	return nil
}
