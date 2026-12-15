package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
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

const sampleChat int64 = -1000000000091

func TestArchiveCLIUsage(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret.sqlite")
	for _, args := range []string{"stats track @Newsroom", "stats track -1000000000091 --archive content", "stats update @Newsroom --archive full", "stats list", "stats serve", "stats serve --interval 6h", "stats untrack @Newsroom"} {
		var out bytes.Buffer
		if code := Run(t.Context(), append(strings.Fields(args), "--dry-run", "--db", file), &out); code != 0 || !strings.Contains(out.String(), "preview") || strings.Contains(out.String(), "secret") {
			t.Fatal(args, code, out.String())
		}
	}
	for _, args := range []string{"stats track me", "stats track @Newsroom --archive all", "stats track", "stats update @Newsroom", "stats update @Newsroom --archive wrong", "stats untrack @Newsroom --archive full", "stats untrack 73", "stats list @Example", "stats serve --timeout 0s", "stats serve --archive full", "stats serve @One @Two", "stats serve --chat @One @Two", "stats track @One --interval 1h", "stats track @Test --archive stats --archive full", "stats collect @Newsroom --archive content"} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	var out bytes.Buffer
	if Run(t.Context(), []string{"stats", "list", "--db", file}, &out) != 0 || !strings.Contains(out.String(), `"channels":[]`) {
		t.Fatal(out.String())
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview or list wrote archive", err)
	}
}

// Exercise the CLI and the actual Unix socket protocol without a live account.
func TestArchiveCommandsEndToEnd(t *testing.T) {
	home, err := os.MkdirTemp("/tmp", "clit-track-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("CLIT_HOME", home)
	t.Setenv("CLIT_PROFILE", "archive")
	dir := filepath.Join(home, "archive")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "account.json"), []byte(`{"app_id":1,"user_id":42,"app_hash":"test"}`), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "clit.sock"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			var req runner.Request
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				t.Error(err)
				conn.Close()
				return
			}
			res := runner.Result{OK: true, Chat: sampleChat}
			if req.Op != "ping" {
				_, req.Op, _ = strings.Cut(req.Op, "/")
				if err := req.Normalize(); err != nil {
					t.Error(err)
				}
				switch req.Op {
				case "channel inspect":
					if req.Target != "@Newsroom" && req.Target != "-1000000000091" {
						t.Error(req.Target)
					}
					res.Channel = &runner.ChannelDetails{Kind: "channel", About: "not for logs"}
				case "stats posts":
					if req.Target != "-1000000000091" {
						t.Error("name was not pinned", req.Target)
					}
					p := runner.ArchivePost{ID: 1, Date: 123}
					if req.Archive.Content {
						p.Content = &runner.PostContent{Text: "not for logs", Media: &runner.Media{Kind: "photo", Name: "../../outside", Size: 4}, Downloadable: true, MediaID: 55}
					}
					res.Page = &runner.ArchivePage{Posts: []runner.ArchivePost{p}, Oldest: 1, Newest: 1}
				case "stats media":
					if req.Message != 1 || req.Archive.MediaID != 55 || req.Target != "-1000000000091" || !strings.HasPrefix(req.Output, filepath.Join(dir, "stats.sqlite.media", "-1000000000091")+"/") {
						t.Error("invalid download", req.Output)
					}
					if err := os.WriteFile(req.Output, []byte("file"), 0600); err != nil {
						t.Error(err)
					}
					res.Bytes = 4
				default:
					t.Errorf("unexpected operation %s", req.Op)
				}
			}
			if err := json.NewEncoder(conn).Encode(res); err != nil {
				t.Error(err)
			}
			conn.Close()
		}
	}()
	defer func() { l.Close(); <-done }()
	run := func(args string, want int) string {
		t.Helper()
		var out bytes.Buffer
		code := Run(t.Context(), strings.Fields("stats "+args), &out)
		if code != want || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "not for logs") || strings.Contains(out.String(), "outside") {
			t.Fatal(args, code, out.String())
		}
		return out.String()
	}
	if got := run("track @Newsroom", 0); !strings.Contains(got, `"archive":"stats"`) {
		t.Fatal(got)
	}
	run("collect @Newsroom", 0)
	run("update @newsroom --archive content", 0)
	run("collect -1000000000091", 0)
	path := filepath.Join(dir, "stats.sqlite")
	if _, err := os.Stat(path + ".media"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected media folder", err)
	}
	run("update @Newsroom --archive full", 0)
	if got := run("collect @Newsroom", 0); !strings.Contains(got, `"files":1`) {
		t.Fatal(got)
	}
	if got := run("collect @Newsroom", 0); strings.Contains(got, `"files"`) {
		t.Fatal("redownloaded file")
	}
	if err := os.Remove(filepath.Join(dir, "account.json")); err != nil {
		t.Fatal(err)
	}
	if got := run("list", 0); !strings.Contains(got, `"archive":"full"`) {
		t.Fatal(got)
	}
	run("update @Newsroom --archive stats", 0)
	run("untrack -1000000000091", 0)
	if got := run("list", 0); !strings.Contains(got, `"channels":[]`) {
		t.Fatal(got)
	}
	run("update @Newsroom --archive full", 1)
	run("status", 0)
	archive, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	var rel, body string
	if err := archive.QueryRow("SELECT path,text FROM media_files JOIN post_versions USING(chat_id,post_id,media_id)").Scan(&rel, &body); err != nil || body != "not for logs" {
		t.Fatal(rel, body, err)
	}
	if b, err := os.ReadFile(filepath.Join(path+".media", rel)); err != nil || string(b) != "file" {
		t.Fatal(err)
	}
}

func TestSharedCollectorReloadAndRateLimit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "test.sqlite")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db, err := stats.Open(ctx, file, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		track := func(id int64, mode string) {
			t.Helper()
			if _, err := db.Track(ctx, id, "", mode); err != nil {
				t.Fatal(err)
			}
		}
		track(sampleChat-2, stats.Stats)
		track(sampleChat-1, stats.Content)
		track(sampleChat, stats.Full)
		start := time.Now()
		calls := 0
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			id, err := strconv.ParseInt(r.Target, 10, 64)
			if err != nil {
				t.Fatal("unexpected unpinned request", r)
			}
			res := runner.Result{OK: true, Chat: id}
			calls++
			switch calls {
			case 1:
				if id != sampleChat-2 || r.Op != "channel inspect" {
					t.Fatal(r)
				}
				res.OK, res.Error, res.RetryAfter = false, "flood wait", 15
			case 2:
				if id != sampleChat-1 || time.Since(start) < 15*time.Second {
					t.Fatal(r, time.Since(start))
				}
				res.Channel = &runner.ChannelDetails{Kind: "channel"}
			case 3:
				if r.Op != "stats posts" || !r.Archive.Content {
					t.Fatal(r)
				}
				if _, err := db.Untrack(ctx, fmt.Sprint(sampleChat)); err != nil {
					t.Fatal(err)
				}
				res.Page = &runner.ArchivePage{Posts: []runner.ArchivePost{{ID: 1, Content: &runner.PostContent{Text: "secret"}}}, Newest: 1, Oldest: 1}
				track(sampleChat-3, stats.Stats)
			case 4:
				if r.Op != "channel inspect" || id != sampleChat-3 {
					t.Fatal(r)
				}
				res.Channel = &runner.ChannelDetails{Kind: "channel"}
			case 5:
				if r.Op != "stats posts" || r.Archive.Content {
					t.Fatal(r)
				}
				res.Page = &runner.ArchivePage{}
				if _, err := db.Update(ctx, fmt.Sprint(sampleChat-1), stats.Stats); err != nil {
					t.Fatal(err)
				}
			case 6:
				if r.Op != "channel inspect" || id != sampleChat-1 {
					t.Fatal(r)
				}
				res.Channel = &runner.ChannelDetails{Kind: "channel"}
			case 7:
				if r.Op != "stats posts" || r.Archive.Content {
					t.Fatal(r)
				}
				cancel()
				return runner.Result{}, ctx.Err()
			default:
				t.Fatalf("unexpected call %+v", r)
			}
			return res, nil
		}
		var out bytes.Buffer
		r := runner.Request{Op: "stats serve", Timeout: time.Second, Limit: 10}
		if err := collectStats(ctx, r, statsOptions{interval: time.Hour}, db, file, fetch, json.NewEncoder(&out)); err != nil {
			t.Fatal(err)
		}
		if calls != 7 || strings.Contains(out.String(), "secret") || strings.Count(out.String(), "\n") != 3 {
			t.Fatal(calls, out.String())
		}
	})
}

func TestArchiveHistoryResumesAfterRestart(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "history.db")
	// First page, a gap too large to fill in one poll, then its remainder.
	for round := 0; round < 3; round++ {
		db, err := stats.Open(ctx, file, false)
		if err != nil {
			t.Fatal(err)
		}
		if round == 0 {
			if _, err := db.Track(ctx, sampleChat, "Example", stats.Stats); err != nil {
				t.Fatal(err)
			}
		}
		calls := 0
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			if r.Target != "-1000000000091" {
				t.Fatal("not pinned", r.Target)
			}
			res := runner.Result{OK: true, Chat: sampleChat}
			if r.Op == "channel inspect" {
				res.Channel = &runner.ChannelDetails{Kind: "channel"}
				return res, nil
			}
			if r.Op != "stats posts" || r.Archive.Content {
				t.Fatal(r)
			}
			calls++
			var start, end int
			switch {
			case r.Before != 0:
				if round != 1 || r.Before != 101 {
					t.Fatalf("unexpected backfill %d in round %d", r.Before, round)
				}
				start, end = 1, 100
			case r.Archive.After != 0:
				if r.Archive.After != 100*(round+1) {
					t.Fatalf("unexpected cursor %d", r.Archive.After)
				}
				start, end = r.Archive.After+1, r.Archive.After+100
			case round == 0:
				start, end = 101, 200
			default:
				start, end = 401, 500
			}
			res.Page = &runner.ArchivePage{Oldest: start, Newest: end}
			for id := start; id <= end; id++ {
				res.Page.Posts = append(res.Page.Posts, runner.ArchivePost{ID: id, Date: 1000 + id})
			}
			return res, nil
		}
		var out bytes.Buffer
		if err := collectStats(ctx, runner.Request{Op: "stats collect", Target: "@Example"}, statsOptions{interval: time.Hour}, db, file, fetch, json.NewEncoder(&out)); err != nil {
			t.Fatal(err)
		}
		got, err := db.Lookup(ctx, "Example")
		if err != nil || got.Newest != []int{200, 300, 500}[round] || got.Before != []int{101, -1, -1}[round] || calls != []int{1, 3, 2}[round] {
			t.Fatal(round, got, err, calls)
		}
		ids, err := db.CheckIDs(ctx, sampleChat, 999)
		if err != nil || len(ids) != []int{100, 400, 500}[round] {
			t.Fatal(round, len(ids), err)
		}
		db.Close()
	}
}

func TestPendingMediaHonorsModeChange(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "archive.sqlite")
	db, err := stats.Open(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := db.Track(ctx, sampleChat, "Newsroom", stats.Full)
	if err != nil {
		t.Fatal(err)
	}
	p := runner.ArchivePost{ID: 3, Content: &runner.PostContent{Downloadable: true, MediaID: 45, Media: &runner.Media{Kind: "video", Size: 3}}}
	start := time.Now()
	if err := db.SaveSnapshot(ctx, tr, &runner.ChannelDetails{}, nil, runner.ArchivePage{Posts: []runner.ArchivePost{p}}, start); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = stats.Open(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f, err := db.NextTransfer(ctx, 0, start)
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	other := t.TempDir()
	if err := os.Symlink(other, file+".media"); err != nil {
		t.Fatal(err)
	}
	c := collector{db: db, path: file}
	e := c.event(sampleChat)
	if err := c.download(ctx, *f, &e); err == nil {
		t.Fatal("allowed symlink media root")
	}
	if entries, err := os.ReadDir(other); err != nil || len(entries) != 0 {
		t.Fatal("unexpected write", entries, err)
	}
	if pending, err := db.NextTransfer(ctx, 0, start); err != nil || pending != nil {
		t.Fatal("no retry delay", pending, err)
	}
	if err := os.Remove(file + ".media"); err != nil {
		t.Fatal(err)
	}
	f, err = db.NextTransfer(ctx, 0, start.Add(2*time.Minute))
	if err != nil || f == nil {
		t.Fatal(f, err)
	}
	var output string
	c.fetch = func(ctx context.Context, r runner.Request) (runner.Result, error) {
		output = r.Output
		if err := os.WriteFile(output, []byte("vid"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Update(ctx, "Newsroom", stats.Content); err != nil {
			t.Fatal(err)
		}
		return runner.Result{OK: true, Chat: sampleChat, Bytes: 3}, nil
	}
	if err := c.download(ctx, *f, &e); !errors.Is(err, stats.ErrChanged) {
		t.Fatal(err)
	}
	if _, err := os.Stat(output); output == "" || !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left unapproved file", output, err)
	}
}
