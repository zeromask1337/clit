package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
)

func TestBackfillArguments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secret.sqlite")
	for _, args := range []string{
		"stats backfill @Newsroom", "stats backfill -1000000000091 --interval 5m --timeout 5m",
		"stats serve --backfill @Newsroom", "stats serve --backfill -1000000000091 --interval 10s",
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), append(strings.Fields(args), "--db", path, "--dry-run"), &out); code != 0 || !strings.Contains(out.String(), "backfill") || strings.Contains(out.String(), "secret") {
			t.Fatal(args, code, out.String())
		}
	}
	for _, args := range []string{"stats backfill", "stats backfill me", "stats backfill @Newsroom --archive full", "stats backfill @A --interval 0s", "stats serve --backfill me", "stats serve @A --backfill @B", "stats collect @A --backfill @B"} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Error("accepted", args)
		}
	}
	var out bytes.Buffer
	if code := Run(t.Context(), []string{"stats", "backfill", "@NotTracked", "--db", path}, &out); code == 0 || !strings.Contains(out.String(), "not tracked") {
		t.Fatal(code, out.String())
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created database", err)
	}
}

func TestBackfillInterruptedTransfer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.sqlite")
	synctest.Test(t, func(t *testing.T) {
		const part = runner.ArchivePartSize
		const size = 2*part + 17
		db, err := stats.Open(t.Context(), path, false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Track(t.Context(), sampleChat, "Newsroom", stats.Full); err != nil {
			t.Fatal(err)
		}
		if _, err = db.Track(t.Context(), sampleChat-1, "Elsewhere", stats.Full); err != nil {
			t.Fatal(err)
		}
		opts, err := parse(strings.Fields("stats backfill @newsroom --interval 2s"))
		if err != nil {
			t.Fatal(err)
		}
		round, polls, reports := 0, 0, 0
		var history []int
		var offsets []int64
		var end bytes.Buffer
		var cancel context.CancelFunc
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			if r.Target != fmt.Sprint(sampleChat) {
				t.Fatal("wrong target", r.Target)
			}
			if err := r.Normalize(); err != nil {
				t.Fatal(err)
			}
			v := runner.Result{OK: true, Chat: sampleChat}
			switch r.Op {
			case "channel inspect":
				polls++
				v.Channel = &runner.ChannelDetails{Kind: "channel", CanViewStats: true}
			case "stats collect":
				reports++
				v.Stats = &runner.ChannelStats{Kind: "channel", MinDate: 1, MaxDate: 2, Metrics: map[string]runner.ChannelMetric{"views": {Current: 2}}}
			case "stats posts":
				if !r.Archive.Content {
					t.Fatal("missing content")
				}
				if len(r.Archive.IDs) != 0 {
					v.Page = &runner.ArchivePage{}
					break
				}
				id := 301
				p := &runner.PostContent{Text: "private text"}
				if r.Before != 0 {
					history = append(history, r.Before)
					switch r.Before {
					case 301:
						id = 201
					case 201:
						id = 1
					default:
						t.Fatal("invalid cursor", r.Before)
					}
				} else {
					p.Downloadable, p.MediaID, p.Media = true, 42, &runner.Media{Kind: "video", Size: size}
				}
				v.Page = &runner.ArchivePage{Oldest: id, Newest: id, Posts: []runner.ArchivePost{{ID: id, Date: 123, Content: p}}}
			case "stats part":
				q := r.Archive
				if q.MediaID != 42 || q.Size != size || r.Message != 301 {
					t.Fatal(q)
				}
				offsets = append(offsets, q.Offset)
				if round == 0 && q.Offset == part {
					cancel()
					return runner.Result{}, ctx.Err()
				}
				time.Sleep(3 * time.Second)
				v.Part = bytes.Repeat([]byte{byte(97 + q.Offset/part)}, int(min(int64(part), size-q.Offset)))
			default:
				t.Fatal("unexpected RPC", r.Op)
			}
			return v, nil
		}
		run := func() {
			ctx, stop := context.WithTimeout(t.Context(), time.Minute)
			cancel = stop
			defer stop()
			if err := collectStats(ctx, opts.request, opts.stats, db, path, fetch, json.NewEncoder(&end)); err != nil {
				t.Fatal(err)
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatal("backfill never finished")
			}
		}
		run()
		if polls != 2 || reports != 2 || strings.Contains(end.String(), `"event":"complete"`) {
			t.Fatal(polls, reports, end.String())
		}
		pending, err := db.NextTransfer(t.Context(), sampleChat, time.Now())
		if err != nil || pending == nil || pending.Received != part || pending.PartID == "" {
			t.Fatal(pending, err)
		}
		db.Close()
		dir := filepath.Join(path+".media", fmt.Sprint(sampleChat))
		stage := filepath.Join(dir, "."+pending.PartID+".part")
		// Simulate a crash after linking the final file but before recording
		// completion. Only bytes at the committed offset may be reused.
		if err := os.Truncate(stage, size); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(stage, filepath.Join(dir, "301-42-"+pending.PartID)); err != nil {
			t.Fatal(err)
		}
		db, err = stats.Open(t.Context(), path, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		round++
		run()
		if fmt.Sprint(offsets) != fmt.Sprint([]int{0, part, part, 2 * part}) || fmt.Sprint(history) != "[301 201]" {
			t.Fatal(offsets, history)
		}
		if reports != polls || reports < 4 || strings.Contains(end.String(), "private text") || strings.Contains(end.String(), "archive_part") || strings.Count(end.String(), `"event":"complete"`) != 1 {
			t.Fatal(polls, reports, end.String())
		}
		saved, err := db.Progress(t.Context())
		if err != nil || len(saved) != 2 || saved[0].Posts != 0 || saved[1].Posts != 3 || !saved[1].HistoryComplete || saved[1].Saved != size || saved[1].Total != size || saved[1].Files != 1 || saved[1].Pending != 0 {
			t.Fatal(saved, err)
		}
		list, err := os.ReadDir(dir)
		if err != nil || len(list) != 1 || strings.HasSuffix(list[0].Name(), ".part") {
			t.Fatal(list, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, list[0].Name()))
		if err != nil || len(data) != size || !bytes.Equal(data[:part], bytes.Repeat([]byte("a"), part)) || !bytes.Equal(data[part:2*part], bytes.Repeat([]byte("b"), part)) || string(data[2*part:]) != strings.Repeat("c", 17) {
			t.Fatal("resumed transfer does not match", err)
		}
		run()
		if len(offsets) != 4 || len(history) != 2 {
			t.Fatal("work repeated", offsets, history)
		}
	})
}

func TestServeBackfillRespectsPollSchedule(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.sqlite")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db, err := stats.Open(ctx, path, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		for i, name := range []string{"Newsroom", "Other"} {
			if _, err = db.Track(ctx, sampleChat-int64(i), name, stats.Stats); err != nil {
				t.Fatal(err)
			}
		}
		opts, err := parse(strings.Fields("stats serve --backfill @Newsroom --interval 2m"))
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		polls := map[int64]int{}
		var history []int
		var waitUntil time.Time
		start := time.Now()
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			if time.Now().Before(waitUntil) {
				t.Fatal("ignored flood wait")
			}
			chat, _ := strconv.ParseInt(r.Target, 10, 64)
			v := runner.Result{OK: true, Chat: chat}
			switch r.Op {
			case "channel inspect":
				if time.Since(start) > 3*time.Minute {
					t.Fatal("collector never returned to normal scheduling")
				}
				if time.Since(start) >= 2*time.Minute && chat == sampleChat {
					cancel()
					return runner.Result{}, ctx.Err()
				}
				polls[chat]++
				v.Channel = &runner.ChannelDetails{Kind: "channel"}
			case "stats posts":
				if r.Archive.Content {
					t.Fatal("fetched content in stats mode")
				}
				id := 10
				if chat != sampleChat && r.Before != 0 && polls[chat] == 2 && time.Since(start) >= 2*time.Minute {
					// The other channel still walks one page on its normal poll.
					v.Page = &runner.ArchivePage{Oldest: 1, Newest: 1}
					return v, nil
				}
				if r.Before != 0 {
					if chat != sampleChat {
						t.Fatal("accelerated unrelated channel")
					}
					history = append(history, r.Before)
					switch len(history) {
					case 1:
						waitUntil = time.Now().Add(11 * time.Second)
						v.OK, v.Error, v.RetryAfter = false, "flood wait", 11
						return v, nil
					case 2:
						v.Page = &runner.ArchivePage{Oldest: 5, Newest: 5}
						return v, nil
					case 3:
						id = 1
					default:
						t.Fatal("history requested past end")
					}
				}
				v.Page = &runner.ArchivePage{Oldest: id, Newest: id, Posts: []runner.ArchivePost{{ID: id}}}
			default:
				t.Fatal(r.Op)
			}
			return v, nil
		}
		if err := collectStats(ctx, opts.request, opts.stats, db, path, fetch, json.NewEncoder(&out)); err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(history) != "[10 10 5]" || polls[sampleChat] != 1 || polls[sampleChat-1] != 2 || strings.Count(out.String(), `"event":"complete"`) != 1 {
			t.Fatal(history, polls, out.String())
		}
		raw, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		var n int
		if err := raw.QueryRow("select count(*) from channel_samples where chat_id=?", sampleChat).Scan(&n); err != nil || n != 1 {
			t.Fatal("history changed subscriber schedule", n, err)
		}
	})
}

func TestBackfillMediaRetryAndOptOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.sqlite")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
		defer cancel()
		db, err := stats.Open(ctx, path, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if _, err := db.Track(ctx, sampleChat, "Example", stats.Full); err != nil {
			t.Fatal(err)
		}
		opts, err := parse(strings.Fields("stats backfill @Example"))
		if err != nil {
			t.Fatal(err)
		}
		attempts := 0
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			v := runner.Result{OK: true, Chat: sampleChat}
			switch r.Op {
			case "channel inspect":
				v.Channel = &runner.ChannelDetails{Kind: "channel"}
			case "stats posts":
				v.Page = &runner.ArchivePage{Oldest: 1, Newest: 2, Posts: []runner.ArchivePost{
					{ID: 2, Content: &runner.PostContent{Downloadable: true, MediaID: 42, Media: &runner.Media{Kind: "photo", Size: 3}}},
					{ID: 1, Content: &runner.PostContent{Downloadable: true, MediaID: 41, Media: &runner.Media{Kind: "video", Size: runner.ArchivePartSize + 1}}},
				}}
			case "stats media":
				if err := os.WriteFile(r.Output, []byte("abc"), 0600); err != nil {
					t.Fatal(err)
				}
				v.Bytes = 3
			case "stats part":
				if r.Archive.Offset == 0 {
					v.Part = make([]byte, runner.ArchivePartSize)
				} else {
					attempts++
					v.OK, v.Error = false, "unavailable"
				}
			default:
				t.Fatal(r.Op)
			}
			return v, nil
		}
		var out bytes.Buffer
		err = collectStats(ctx, opts.request, opts.stats, db, path, fetch, json.NewEncoder(&out))
		if err == nil || attempts != 3 || strings.Contains(out.String(), `"event":"complete"`) {
			t.Fatal(err, attempts, out.String())
		}
		pending, err := db.NextTransfer(ctx, sampleChat, time.Now().Add(time.Hour))
		if err != nil || pending == nil || pending.Received != runner.ArchivePartSize {
			t.Fatal(err, pending)
		}
		dir := filepath.Join(path+".media", fmt.Sprint(sampleChat))
		stage := filepath.Join(dir, "."+pending.PartID+".part")
		// If the saved prefix is lost, the next attempt must restart at
		// zero and remove the bad staging file before it can be reused.
		if err := os.Truncate(stage, 1); err != nil {
			t.Fatal(err)
		}
		c := collector{db: db, path: path, fetch: fetch}
		e := c.event(sampleChat)
		if err := c.download(ctx, *pending, &e); err != nil || e.Bytes != 0 {
			t.Fatal(err, e.Bytes)
		}
		if _, err := os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("retained truncated file", err)
		}
		restart, err := db.NextTransfer(ctx, sampleChat, time.Now().Add(time.Hour))
		if err != nil || restart == nil || restart.Received != 0 || restart.PartID != "" {
			t.Fatal(err, restart)
		}
		if err := c.download(ctx, *restart, &e); err != nil {
			t.Fatal(err)
		}
		pending, err = db.NextTransfer(ctx, sampleChat, time.Now().Add(time.Hour))
		if err != nil || pending == nil || pending.Received != runner.ArchivePartSize {
			t.Fatal(err, pending)
		}
		stage = filepath.Join(dir, "."+pending.PartID+".part")
		if _, err := os.Stat(stage); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		if code := Run(ctx, []string{"stats", "update", "@Example", "--archive", "content", "--db", path}, &out); code != 0 {
			t.Fatal(code, out.String())
		}
		if _, err := os.Stat(stage); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("retained canceled transfer", err)
		}
		list, err := os.ReadDir(dir)
		if err != nil || len(list) != 1 {
			t.Fatal(list, err)
		}
		if data, err := os.ReadFile(filepath.Join(dir, list[0].Name())); err != nil || string(data) != "abc" {
			t.Fatal("lost completed media", err)
		}
	})
}

func TestBackfillClosesDowntimeGap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.sqlite")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		db, err := stats.Open(ctx, path, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		tr, err := db.Track(ctx, sampleChat, "Example", stats.Stats)
		if err != nil {
			t.Fatal(err)
		}
		tr.Newest, tr.Before = 100, -1
		if err := db.SaveSnapshot(ctx, tr, &runner.ChannelDetails{}, nil, runner.ArchivePage{}, time.Now()); err != nil {
			t.Fatal(err)
		}
		opts, err := parse(strings.Fields("stats backfill @Example"))
		if err != nil {
			t.Fatal(err)
		}
		var cursors []int
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			v := runner.Result{OK: true, Chat: sampleChat}
			switch r.Op {
			case "channel inspect":
				v.Channel = &runner.ChannelDetails{Kind: "channel"}
			case "stats posts":
				if r.Before != 0 || r.Archive.Content {
					t.Fatal(r)
				}
				after := r.Archive.After
				cursors = append(cursors, after)
				if after == 0 {
					after = 400
				}
				v.Page = &runner.ArchivePage{Oldest: after + 1, Newest: after + 100}
				for i := 1; i <= 100; i++ {
					v.Page.Posts = append(v.Page.Posts, runner.ArchivePost{ID: after + i})
				}
			default:
				t.Fatal(r.Op)
			}
			return v, nil
		}
		var out bytes.Buffer
		if err = collectStats(ctx, opts.request, opts.stats, db, path, fetch, json.NewEncoder(&out)); err != nil {
			t.Fatal(err)
		}
		ids, err := db.CheckIDs(ctx, sampleChat, 500)
		if err != nil || len(ids) != 400 || !strings.Contains(out.String(), `"event":"complete"`) || fmt.Sprint(cursors) != "[0 100 200 300]" {
			t.Fatal(err, len(ids), cursors, out.String())
		}
	})
}
