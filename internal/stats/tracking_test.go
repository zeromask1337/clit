package stats

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestUpgradeKeepsPreviousArchiveOptIn(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "archive.sqlite")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(schema + fmt.Sprintf(`PRAGMA application_id=%d; PRAGMA user_version=1;
		INSERT INTO post_stats VALUES(%d,'message',26,19,3,7,10);
		INSERT INTO daily_stats VALUES(%d,'tgstat','subscribers','n','2026-03-04',2,9);`, applicationID, chatID, chatID))
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	for _, ro := range []bool{true, false, true} {
		db, err := Open(ctx, file, ro)
		if err != nil {
			t.Fatal(err)
		}
		c, err := db.List(ctx)
		if err != nil || len(c) != 0 {
			t.Fatal(c, err)
		}
		coverage, err := db.Coverage(ctx)
		if err != nil || len(coverage) != 2 || coverage[0].PostSamples != 1 || coverage[1].DailyPoints != 1 {
			t.Fatal(coverage, err)
		}
		var views int
		if err := db.db.QueryRow("SELECT views FROM post_stats WHERE post_id=26").Scan(&views); err != nil || views != 19 {
			t.Fatal(views, err)
		}
		db.Close()
	}
}

func TestIndependentTracking(t *testing.T) {
	ctx := t.Context()
	file := filepath.Join(t.TempDir(), "archive.sqlite")
	s, err := Open(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	other, err := Open(ctx, file, false)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	a, err := s.Track(ctx, chatID, "@AChannel", Full)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Track(ctx, chatID, "AChannel", Stats); err == nil {
		t.Fatal("silently changed mode")
	}
	if _, err := s.Track(ctx, chatID-1, "achannel", Content); err == nil {
		t.Fatal("reassigned active username")
	}
	b, err := s.Track(ctx, chatID-1, "BChannel", Stats)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Update(ctx, "@other", Content); !errors.Is(err, ErrNotTracked) {
		t.Fatal(err)
	}
	u, err := other.Update(ctx, "@achannel", Content)
	if err != nil || u.Revision == a.Revision || u.Chat != chatID || u.Archive != Content {
		t.Fatal(u, err)
	}
	if _, err := other.Untrack(ctx, fmt.Sprint(chatID)); err != nil {
		t.Fatal(err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0] != b {
		t.Fatal(list, err)
	}
}
