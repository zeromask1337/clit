package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"clit/internal/stats"
)

// A backfill belongs to one configuration of one signed channel. The durable
// cursors are in SQLite. A fresh poll establishes the upper bound on restart.
type historyJob struct {
	channel  stats.Tracking
	recent   int
	through  int
	started  bool
	schedule pollSchedule
}

func (j *historyJob) matches(t stats.Tracking) bool {
	return j != nil && t.Chat == j.channel.Chat && t.Revision == j.channel.Revision
}

func (j *historyJob) caughtUp(t stats.Tracking) bool {
	return j.started && t.Before == -1 && t.Newest >= j.through
}

// Fill any gap left by downtime before walking the older history. Service
// messages count towards Telegram's page limit, even on a page with no posts.
func (c collector) historyPage(ctx context.Context, t stats.Tracking, e *statsEvent) error {
	before, after := t.Before, 0
	if t.Newest < c.job.through {
		before, after = 0, t.Newest
	}
	page, err := c.page(ctx, e, t, before, after, nil)
	if err != nil {
		return err
	}
	newest, before := t.Newest, t.Before
	if after != 0 {
		newest = page.Newest
		if newest == 0 || newest >= c.job.recent-1 {
			// The latest page is already committed by the regular poll.
			newest = max(newest, c.job.through)
		}
	} else {
		before = page.Oldest
		if before <= 1 {
			before = -1
		}
	}
	e.Step = "save history"
	if err := c.db.SaveHistory(ctx, t, newest, before, *page, time.Now()); err != nil {
		return err
	}
	if t.Archive == stats.Full {
		if err := c.cleanParts(ctx); err != nil {
			return err
		}
	}
	e.PostSamples, e.Before, e.Step = len(page.Posts), before, ""
	return nil
}

// Run at most one history request between checks for scheduled statistics.
// A finished history cursor alone doesn't mean all media has been saved.
func (c *collector) advanceHistory(ctx context.Context, enc *json.Encoder, wake *time.Time) (bool, error) {
	j := c.job
	t, err := c.db.Lookup(ctx, strconv.FormatInt(j.channel.Chat, 10))
	if err != nil && !errors.Is(err, stats.ErrNotTracked) {
		return false, err
	}
	if !j.matches(t) {
		c.job = nil
		if c.request.Op == "stats backfill" {
			return false, stats.ErrChanged
		}
		return false, nil
	}
	if !j.started {
		return false, nil
	}
	e := c.event(t.Chat)
	e.Action, e.Archive = "stats backfill", t.Archive
	if j.caughtUp(t) {
		pending, err := c.db.HasPending(ctx, t.Chat)
		if err != nil || pending {
			return false, err
		}
		e.OK, e.Event = true, "complete"
		c.job = nil
		return c.request.Op == "stats backfill", enc.Encode(e)
	}
	s := &j.schedule
	if !time.Now().Before(s.next) {
		e.Event = "page"
		err := c.historyPage(ctx, t, &e)
		if errors.Is(err, stats.ErrChanged) {
			return false, nil
		}
		if ctx.Err() != nil {
			return true, nil
		}
		s.schedule(&e, err, time.Second)
		if err := enc.Encode(e); err != nil {
			return false, err
		}
		if err != nil && c.request.Op == "stats backfill" && e.RetryAfter == 0 {
			return false, err
		}
		statsWait(ctx, max(250*time.Millisecond, time.Duration(e.RetryAfter)*time.Second))
	}
	if s.next.Before(*wake) {
		*wake = s.next
	}
	return false, nil
}
