package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"clit/internal/runner"
	"clit/internal/stats"
)

func TestStatsUsageAndPreview(t *testing.T) {
	t.Setenv("TGSTAT_TOKEN", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.sqlite")
	for _, args := range []string{
		"stats collect @Newsroom", "stats serve -1000000000091 --interval 6h",
		"stats import-tgstat -1000000000091 --file ./secret.json",
		"stats import-tgstat @Newsroom --start-date 2026-01-01 --end-date 2026-01-02 --metric subscribers",
	} {
		var out bytes.Buffer
		if code := Run(t.Context(), append(strings.Fields(args), "--db", path, "--dry-run"), &out); code != 0 || !json.Valid(out.Bytes()) || !strings.Contains(out.String(), `"preview"`) || strings.Contains(out.String(), "secret") {
			t.Fatal(args, code, out.String())
		}
	}
	for _, args := range []string{
		"stats serve me", "stats serve @Newsroom --interval 0s", "stats serve @Newsroom --interval -1s", "stats collect @Newsroom --interval 2h",
		"stats import-tgstat @Newsroom", "stats import-tgstat @Newsroom --file test", "stats import-tgstat 33 --file test",
		"stats import-tgstat -1000000000091 --file test --metric views", "stats import-tgstat @Newsroom --start-date 2026-02-29 --end-date 2026-03-01",
		"stats import-tgstat @Newsroom --start-date 2026-03-01 --end-date 2026-02-27", "stats import-tgstat @Newsroom --start-date 2026-02-01 --end-date 2026-02-01 --metric other",
		"stats status --interval 5h", "channel stats @Newsroom --db db", "stats serve @Newsroom --db one --db two",
	} {
		if _, err := parse(strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	var out bytes.Buffer
	args := []string{"stats", "import-tgstat", "@Newsroom", "--start-date", "2026-01-01", "--end-date", "2026-01-01", "--db", path}
	if code := Run(t.Context(), args, &out); code != 1 || !strings.Contains(out.String(), "TGSTAT_TOKEN") {
		t.Fatal(code, out.String())
	}
	out.Reset()
	if code := Run(t.Context(), []string{"stats", "status", "--db", path}, &out); code != 1 {
		t.Fatal(code, out.String())
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("unexpected file", entries, err)
	}
}

func TestTGStatFileImportAndOfflineStatus(t *testing.T) {
	dir := t.TempDir()
	path, input := filepath.Join(dir, "stats.sqlite"), filepath.Join(dir, "saved.json")
	if err := os.WriteFile(input, []byte(`{"status":"ok","response":[{"period":"2025-01-01","participants_count":30},{"period":"2025-01-02","participants_count":40}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TGSTAT_TOKEN", "")
	for range 2 {
		var out bytes.Buffer
		args := []string{"stats", "import-tgstat", "-1000000000091", "--db", path, "--file", input}
		code := Run(t.Context(), args, &out)
		var event statsEvent
		if err := json.Unmarshal(out.Bytes(), &event); code != 0 || err != nil || !event.OK || event.DailyPoints != 2 || event.Chat != -1000000000091 {
			t.Fatal(code, out.String(), err)
		}
	}
	var out bytes.Buffer
	code := Run(t.Context(), []string{"stats", "status", "--db", path}, &out)
	var status struct{ Coverage []stats.Coverage }
	if err := json.Unmarshal(out.Bytes(), &status); err != nil || code != 0 || len(status.Coverage) != 1 || status.Coverage[0].Source != "tgstat" || status.Coverage[0].FirstDay != "2025-01-01" || status.Coverage[0].DailyPoints != 2 {
		t.Fatal(code, out.String(), err)
	}
}

func TestStatsCollectorRetriesAndPinsID(t *testing.T) {
	file := filepath.Join(t.TempDir(), "history.sqlite")
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		db, err := stats.Open(ctx, file, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		start := time.Now()
		var out bytes.Buffer
		r := runner.Request{Op: "stats serve", Target: "@Newsroom"}
		calls := 0
		fetch := func(ctx context.Context, r runner.Request) (runner.Result, error) {
			switch r.Op {
			case "stats posts":
				return runner.Result{OK: true, Chat: -1000000000091, ChannelsResult: runner.ChannelsResult{Page: &runner.ArchivePage{}}}, nil
			case "channel inspect":
				if calls > 0 && r.Target != "-1000000000091" {
					t.Fatal("lost signed ID on inspect", r.Target)
				}
				return runner.Result{OK: true, Chat: -1000000000091, ChannelsResult: runner.ChannelsResult{Channel: &runner.ChannelDetails{Kind: "channel", CanViewStats: true}}}, nil
			case "stats collect":
			default:
				t.Fatal(r.Op)
			}
			calls++
			if calls > 1 && r.Target != "-1000000000091" {
				t.Fatal("lost signed ID", r.Target)
			}
			switch calls {
			case 1:
				if time.Since(start) != 0 {
					t.Fatal("first poll delayed")
				}
			case 2:
				if time.Since(start) != time.Hour {
					t.Fatal("unexpected interval")
				}
				return runner.Result{Error: "rate limited", ChannelsResult: runner.ChannelsResult{RetryAfter: 180}}, nil
			case 3:
				if time.Since(start) != time.Hour+3*time.Minute {
					t.Fatal("retry did not respect flood wait")
				}
			case 4:
				if time.Since(start) != 2*time.Hour+3*time.Minute {
					t.Fatal("interval not restored")
				}
				cancel()
				return runner.Result{}, ctx.Err()
			default:
				t.Fatal("poll after cancellation")
			}
			s := &runner.ChannelStats{
				Kind: "channel", MinDate: 1, MaxDate: 2,
				Metrics: map[string]runner.ChannelMetric{"followers": {}},
				Daily:   []runner.DailyStat{{Day: "2026-01-01", Graph: "growth", Series: "private", Value: 22}},
			}
			return runner.Result{Chat: -1000000000091, OK: true, ChannelsResult: runner.ChannelsResult{Stats: s}}, nil
		}
		if err := collectStats(ctx, r, statsOptions{interval: time.Hour}, db, file, fetch, json.NewEncoder(&out)); err != nil {
			t.Fatal(err)
		}
		if calls != 4 || strings.Count(out.String(), "\n") != 3 || strings.Contains(out.String(), "private") || !strings.Contains(out.String(), `"next_in":"3m0s"`) {
			t.Fatal(calls, out.String())
		}
		if coverage, err := db.Coverage(t.Context()); err != nil || len(coverage) != 1 || coverage[0].DailyPoints != 1 {
			t.Fatal(coverage, err)
		}
	})
}
