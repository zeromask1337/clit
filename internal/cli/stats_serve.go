package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
	"golang.org/x/sys/unix"
)

type pollSchedule struct {
	next     time.Time
	backoff  time.Duration
	revision string
}

func (s *pollSchedule) schedule(e *statsEvent, err error, interval time.Duration) {
	delay := interval
	e.OK = err == nil
	if err != nil {
		e.Error = err.Error()
		if s.backoff == 0 {
			s.backoff = time.Minute
		}
		delay = max(s.backoff, time.Duration(e.RetryAfter)*time.Second)
		s.backoff = min(s.backoff*2, time.Hour, max(interval, time.Minute))
	} else {
		s.backoff = 0
	}
	e.NextIn = delay.String()
	s.next = time.Now().Add(delay)
}

func statsWait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// A single foreground worker per archive owns the schedule. The lock is
// independent of SQLite so other commands can change the list at any time.
func collectStats(ctx context.Context, r runner.Request, o statsOptions, db *stats.Store, path string, fetch statsFetch, enc *json.Encoder) error {
	c := collector{db: db, path: path, fetch: fetch, request: r}
	if err := c.cleanParts(ctx); err != nil {
		return err
	}
	if r.Op == "stats collect" {
		return c.single(ctx, o.interval, enc)
	}
	var only int64
	if o.backfill != "" || r.Target != "" {
		name := o.backfill
		if name == "" {
			name = r.Target
		}
		t, err := db.Lookup(ctx, name)
		if errors.Is(err, stats.ErrNotTracked) && o.backfill == "" {
			return c.single(ctx, o.interval, enc)
		}
		if err != nil {
			return err
		}
		if r.Target != "" {
			only = t.Chat
		}
		if o.backfill != "" {
			c.job = &historyJob{channel: t}
		}
	}
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) {
			return errors.New("a collector is already serving this archive")
		}
		return err
	}
	err = c.serve(ctx, only, o.interval, enc)
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return nil
	}
	return err
}

func (c collector) event(chat int64) statsEvent {
	return statsEvent{Result: runner.Result{Action: c.request.Op, Chat: chat}, DB: c.path, Source: "telegram"}
}

// Preserve the explicit single-chat form. Pin the ID once resolved, even
// when a later request in the same poll failed.
func (c collector) single(ctx context.Context, interval time.Duration, enc *json.Encoder) error {
	var schedule pollSchedule
	var pinned int64
	var wasTracked bool
	for ctx.Err() == nil {
		target := c.request.Target
		if pinned != 0 {
			target = strconv.FormatInt(pinned, 10)
		}
		t, err := c.db.Lookup(ctx, target)
		if errors.Is(err, stats.ErrNotTracked) {
			if wasTracked {
				return nil
			}
			t = stats.Tracking{Chat: pinned}
		} else if err != nil {
			return err
		}
		e := c.event(t.Chat)
		err = c.poll(ctx, &t, &e)
		wasTracked = t.Revision != ""
		pinned = e.Chat
		if err == nil && e.Archive == stats.Full {
			err = c.drainTransfers(ctx, &e)
		}
		if c.request.Op == "stats collect" {
			if err != nil {
				return err
			}
			e.OK = true
			return enc.Encode(e)
		}
		if ctx.Err() != nil {
			return nil
		}
		schedule.schedule(&e, err, interval)
		if err := enc.Encode(e); err != nil {
			return err
		}
		statsWait(ctx, time.Until(schedule.next))
	}
	return nil
}

func (c collector) drainTransfers(ctx context.Context, e *statsEvent) error {
	for {
		f, err := c.db.NextTransfer(ctx, e.Chat, time.Now())
		if err != nil || f == nil {
			return err
		}
		if err := c.download(ctx, *f, e); err != nil {
			return err
		}
	}
}

// Reload the explicit list while idle and recheck each revision before its
// poll. Slow or inaccessible channels have their own retry timers. Telegram
// flood waits apply to the entire worker, including media.
func (c collector) serve(ctx context.Context, only int64, interval time.Duration, enc *json.Encoder) error {
	schedules := map[int64]pollSchedule{}
	failures := map[stats.Transfer]int{}
	for ctx.Err() == nil {
		var list []stats.Tracking
		var err error
		if only == 0 {
			list, err = c.db.List(ctx)
		} else {
			var t stats.Tracking
			t, err = c.db.Lookup(ctx, strconv.FormatInt(only, 10))
			if errors.Is(err, stats.ErrNotTracked) && c.job == nil {
				return nil
			}
			if err == nil && c.job != nil && !c.job.matches(t) {
				return stats.ErrChanged
			}
			list = []stats.Tracking{t}
		}
		if err != nil {
			return err
		}
		active := make(map[int64]pollSchedule, len(list))
		wake := time.Now().Add(5 * time.Second)
		for _, t := range list {
			s := schedules[t.Chat]
			if s.revision != t.Revision {
				s = pollSchedule{revision: t.Revision}
			}
			if !time.Now().Before(s.next) {
				e := c.event(t.Chat)
				if c.request.Op == "stats backfill" {
					e.Action = "stats collect"
				}
				err := c.poll(ctx, &t, &e)
				if ctx.Err() != nil {
					return nil
				}
				if errors.Is(err, stats.ErrChanged) {
					continue
				}
				s.schedule(&e, err, interval)
				if err := enc.Encode(e); err != nil {
					return err
				}
				if err != nil && c.request.Op == "stats backfill" && e.RetryAfter == 0 && !c.job.started {
					return err
				}
				statsWait(ctx, max(250*time.Millisecond, time.Duration(e.RetryAfter)*time.Second))
				if ctx.Err() != nil {
					return nil
				}
			}
			active[t.Chat] = s
			if s.next.Before(wake) {
				wake = s.next
			}
		}
		schedules = active
		if c.job != nil {
			done, err := c.advanceHistory(ctx, enc, &wake)
			if err != nil || done || ctx.Err() != nil {
				return err
			}
		}
		// Bound media work so even multi-gigabyte files yield to polls.
		file, err := c.db.NextTransfer(ctx, only, time.Now())
		if err != nil {
			return err
		}
		if file == nil {
			statsWait(ctx, time.Until(wake))
			continue
		}
		e := c.event(file.Chat)
		e.Action, e.MessageID, e.Archive = "stats media", file.PostID, stats.Full
		err = c.download(ctx, *file, &e)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, stats.ErrChanged) {
			statsWait(ctx, 250*time.Millisecond)
			continue
		}
		e.OK = err == nil
		if err != nil {
			e.Error = err.Error()
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
		// The finite command must not hang forever on an inaccessible file.
		// Successful checkpoints reset the budget. A flood wait is separate.
		if c.request.Op == "stats backfill" {
			if err == nil {
				delete(failures, *file)
			} else if e.RetryAfter == 0 {
				failures[*file]++
				if failures[*file] >= 3 {
					return errors.New("media still unavailable after three attempts, rerun backfill to resume")
				}
			}
		}
		statsWait(ctx, max(250*time.Millisecond, time.Duration(e.RetryAfter)*time.Second))
	}
	return nil
}
