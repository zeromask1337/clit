package cli

import (
	"context"
	"errors"
	"strconv"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
)

type collector struct {
	db      *stats.Store
	path    string
	fetch   statsFetch
	request runner.Request
	job     *historyJob
}

// Keep raw Telegram results out of JSON Lines, including on partial failure.
func (c collector) read(ctx context.Context, e *statsEvent, r runner.Request) (runner.Result, error) {
	e.Step = r.Op
	res, err := c.fetch(ctx, r)
	e.MS += res.MS
	if r.Debug {
		e.Trace = append(e.Trace, res.Trace...)
	}
	e.RetryAfter = res.RetryAfter
	if err != nil {
		return res, err
	}
	if !res.OK {
		return res, errors.New(res.Error)
	}
	if res.Chat == 0 || e.Chat != 0 && res.Chat != e.Chat {
		return res, errors.New("channel identity changed")
	}
	e.Chat = res.Chat
	return res, nil
}

// The tracking list is pinned to signed IDs. A direct, one-off collection
// uses the selected mode if present, and otherwise only saves counters.
func (c collector) poll(ctx context.Context, t *stats.Tracking, e *statsEvent) error {
	r := c.request
	r.Op = "channel inspect"
	if t.Chat != 0 {
		r.Target = strconv.FormatInt(t.Chat, 10)
		e.Chat = t.Chat
	}
	if t.Revision != "" {
		current, err := c.db.Lookup(ctx, r.Target)
		if errors.Is(err, stats.ErrNotTracked) || err == nil && current.Revision != t.Revision {
			return stats.ErrChanged
		}
		if err != nil {
			return err
		}
		*t = current
	}
	res, err := c.read(ctx, e, r)
	if err != nil {
		return err
	}
	details := res.Channel
	if details == nil || details.Kind != "channel" && details.Kind != "supergroup" {
		return errors.New("missing channel details")
	}
	r.Target = strconv.FormatInt(res.Chat, 10)
	if t.Revision == "" {
		*t, err = c.db.Lookup(ctx, r.Target)
		if errors.Is(err, stats.ErrNotTracked) {
			*t = stats.Tracking{Chat: res.Chat, Archive: stats.Stats}
		} else if err != nil {
			return err
		}
	}
	e.Archive = t.Archive
	var page runner.ArchivePage
	if details.Kind == "channel" {
		page, err = c.pages(ctx, e, t)
		if err != nil {
			return err
		}
	} else if t.Revision != "" || !details.CanViewStats {
		return errors.New("supergroup collection requires access to admin statistics")
	}
	var report *runner.ChannelStats
	var reportErr error
	if details.CanViewStats {
		r.Op = "stats collect"
		res, reportErr = c.read(ctx, e, r)
		if reportErr == nil {
			report = res.Stats
			if report == nil {
				return errors.New("missing admin report")
			}
			e.DailyPoints, e.Unavailable = len(report.Daily), report.Unavailable
		} else if details.Kind != "channel" {
			return reportErr
		}
	}
	e.Step = "save statistics"
	if err := c.db.SaveSnapshot(ctx, *t, details, report, page, time.Now()); err != nil {
		return err
	}
	if c.job.matches(*t) {
		c.job.recent, c.job.through = page.Oldest, page.Newest
		c.job.started = true
	}
	if t.Archive == stats.Full {
		if err := c.cleanParts(ctx); err != nil {
			return err
		}
	}
	e.PostSamples = len(page.Posts)
	if report != nil {
		seen := map[int]bool{}
		for _, p := range page.Posts {
			seen[p.ID] = true
		}
		for _, p := range report.Posts {
			if p.Kind != "message" || !seen[p.ID] {
				e.PostSamples++
			}
		}
	}
	if reportErr != nil {
		e.Done = []string{"public snapshot"}
		e.Step = "admin statistics"
		return reportErr
	}
	e.Step = ""
	return nil
}

const archivePageSize = 100

func (c collector) page(ctx context.Context, e *statsEvent, t stats.Tracking, before, after int, ids []int) (*runner.ArchivePage, error) {
	r := c.request
	r.Op, r.Limit, r.Target = "stats posts", archivePageSize, strconv.FormatInt(t.Chat, 10)
	r.Before = before
	r.Archive = &runner.ArchiveQuery{Content: t.Archive != stats.Stats, After: after, IDs: ids}
	res, err := c.read(ctx, e, r)
	if err != nil {
		return nil, err
	}
	p := res.Page
	if p == nil || before > 0 && p.Oldest >= before || after > 0 && p.Newest != 0 && p.Newest <= after {
		return nil, errors.New("invalid archive page")
	}
	return p, nil
}

func (c collector) pages(ctx context.Context, e *statsEvent, t *stats.Tracking) (runner.ArchivePage, error) {
	var all runner.ArchivePage
	seen := make(map[int]bool)
	load := func(before, after int, ids []int) (*runner.ArchivePage, error) {
		p, err := c.page(ctx, e, *t, before, after, ids)
		if err != nil {
			return nil, err
		}
		for _, post := range p.Posts {
			if !seen[post.ID] {
				seen[post.ID] = true
				all.Posts = append(all.Posts, post)
			}
		}
		all.Deleted = append(all.Deleted, p.Deleted...)
		return p, nil
	}
	recent, err := load(0, 0, nil)
	if err != nil {
		return all, err
	}
	if t.Revision == "" {
		return all, nil
	}
	all.Oldest, all.Newest = recent.Oldest, recent.Newest
	// If there is a gap after downtime, catch up one page at a time from
	// the last contiguous ID. Always sample the newest posts as well.
	newest := max(t.Newest, recent.Newest)
	if t.Newest > 0 && recent.Oldest > t.Newest+1 {
		more, err := load(0, t.Newest, nil)
		if err != nil {
			return all, err
		}
		if more.Newest < recent.Oldest-1 {
			newest = max(t.Newest, more.Newest)
		}
	}
	t.Newest = newest
	// Walk older history one page per poll, independently of discovery.
	if t.Before == 0 {
		t.Before = recent.Oldest
	} else if t.Before > 0 && !c.job.matches(*t) {
		older, err := load(t.Before, 0, nil)
		if err != nil {
			return all, err
		}
		t.Before = older.Oldest
	}
	if t.Before <= 1 {
		t.Before = -1
	}
	if t.Archive != stats.Stats {
		ids, err := c.db.CheckIDs(ctx, t.Chat, archivePageSize)
		if err != nil {
			return all, err
		}
		missing := ids[:0]
		for _, id := range ids {
			if !seen[id] {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			_, err = load(0, 0, missing)
		}
		if err != nil {
			return all, err
		}
	}
	return all, nil
}
