package stats

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"clit/internal/runner"
)

const chatID int64 = -1000000000091

func TestArchiveRefreshAndReopen(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "history #1?.sqlite")
	db, err := Open(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Unix(1800000000, 0)
	d1 := runner.DailyStat{Day: "2026-01-01", Graph: "growth", Series: "Followers", Value: 12}
	d2 := runner.DailyStat{Day: "2026-01-02", Graph: "growth", Series: "Followers", Value: 13}
	report := &runner.ChannelStats{
		Kind: "channel", MinDate: 100, MaxDate: 200, Metrics: map[string]runner.ChannelMetric{"followers": {Current: 13, Previous: 12}},
		EnabledNotifications: &runner.ChannelNotifications{Part: 0, Total: 13},
		Daily:                []runner.DailyStat{d1, d2}, Posts: []runner.PostStat{{Kind: "message", ID: 5, Views: 22}, {Kind: "story", ID: 5, Views: 16}},
	}
	if err := db.SaveTelegram(ctx, chatID, report, at); err != nil {
		t.Fatal(err)
	}
	d2.Value = 14
	report.Daily = []runner.DailyStat{d2}
	report.Posts[0].Views = 33
	at = at.Add(time.Hour)
	for range 2 {
		if err := db.SaveTelegram(ctx, chatID, report, at); err != nil {
			t.Fatal(err)
		}
	}
	d2.Value = 18
	if err := db.SaveTGStat(ctx, chatID, []runner.DailyStat{d2}, at); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTGStat(ctx, chatID-1, []runner.DailyStat{d2}, at); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(file); err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal(fi, err)
	}
	reader, err := Open(ctx, file, true)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	status, err := reader.Coverage(ctx)
	if err != nil || len(status) != 3 || status[1] != (Coverage{Chat: chatID, Source: "telegram", FirstDay: d1.Day, LastDay: d2.Day, DailyPoints: 2, Periods: 1, PostSamples: 4, LastSaved: at.Unix()}) || status[2].Source != "tgstat" || status[2].DailyPoints != 1 {
		t.Fatal(status, err)
	}
	var value float64
	if err := reader.db.QueryRow("SELECT value FROM daily_stats WHERE chat_id=? AND source='telegram' AND day=?", chatID, d2.Day).Scan(&value); err != nil || value != 14 {
		t.Fatal(value, err)
	}
	if err := reader.SaveTGStat(ctx, chatID, []runner.DailyStat{d1}, at); err == nil {
		t.Fatal("write to read-only connection")
	}
}

func TestPollRollback(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "history.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	report := &runner.ChannelStats{Kind: "channel", MinDate: 100, MaxDate: 200, Metrics: map[string]runner.ChannelMetric{"followers": {}},
		Daily: []runner.DailyStat{{Day: "2026-01-01", Graph: "growth", Series: "Followers", Value: 12}},
		Posts: []runner.PostStat{{Kind: "message", ID: 1}, {Kind: "story", ID: 0}}}
	if err := db.SaveTelegram(ctx, chatID, report, time.Now()); err == nil {
		t.Fatal("accepted invalid post")
	}
	if status, err := db.Coverage(ctx); err != nil || len(status) != 0 {
		t.Fatal(status, err)
	}
}

func TestArchiveRejectsOtherFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "other")
	if s, err := Open(t.Context(), path, true); err == nil {
		s.Close()
		t.Fatal("created database in read-only mode")
	}
	if err := os.WriteFile(path, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, link, dir} {
		if s, err := Open(t.Context(), f, false); err == nil {
			s.Close()
			t.Fatal("accepted", f)
		}
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "untouched" {
		t.Fatal(err)
	}
}
