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
func collectStats(ctx context.Context, r runner.Request, interval time.Duration, db *stats.Store, path string, fetch statsFetch, enc *json.Encoder) error {
	c := collector{db: db, path: path, fetch: fetch, request: r}
	if r.Target != "" {
		return c.single(ctx, interval, enc)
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
	err = c.serve(ctx, interval, enc)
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
		e.Files++
	}
}

// Reload the explicit list while idle and recheck each revision before its
// poll. Slow or inaccessible channels have their own retry timers. Telegram
// flood waits apply to the entire worker, including media.
func (c collector) serve(ctx context.Context, interval time.Duration, enc *json.Encoder) error {
	schedules := map[int64]pollSchedule{}
	for ctx.Err() == nil {
		list, err := c.db.List(ctx)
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
		// Transfer one file at a time between rounds. Pending transfers live
		// in SQLite, so large archives can resume across restarts.
		file, err := c.db.NextTransfer(ctx, 0, time.Now())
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
			continue
		}
		e.OK = err == nil
		if err != nil {
			e.Error = err.Error()
		} else {
			e.Files = 1
		}
		if err := enc.Encode(e); err != nil {
			return err
		}
		statsWait(ctx, max(250*time.Millisecond, time.Duration(e.RetryAfter)*time.Second))
	}
	return nil
}
