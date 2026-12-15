package stats

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"clit/internal/runner"
)

func TestUpgradeAndCheckpointV2(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history.sqlite")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = raw.Exec(schema + archiveSchema + fmt.Sprintf(`
	    PRAGMA application_id=%d;
	    PRAGMA user_version=2;
	    INSERT INTO tracked_channels VALUES(%d,'example','full','test',42,17);
	    INSERT INTO media_files VALUES(%d,3,7,10,'done',0),(%d,4,8,%d,NULL,0);`,
		applicationID, chatID, chatID, chatID, 2*runner.ArchivePartSize))
	if err != nil {
		t.Fatal(err)
	}
	raw.Close()
	for _, readOnly := range []bool{true, false} {
		db, err := Open(ctx, path, readOnly)
		if err != nil {
			t.Fatal(err)
		}
		progress, err := db.Progress(ctx)
		if err != nil || len(progress) != 1 || progress[0].Saved != 10 || progress[0].Files != 1 || progress[0].Pending != 1 {
			t.Fatal(progress, err)
		}
		if readOnly {
			if db.version != 2 {
				t.Fatal("offline status migrated the database")
			}
			db.Close()
			continue
		}
		defer db.Close()
		tr, err := db.Lookup(ctx, "@example")
		if err != nil || tr.Newest != 42 || tr.Before != 17 || tr.Archive != Full || db.version != 3 {
			t.Fatal(tr, err)
		}
		f, err := db.NextTransfer(ctx, 0, time.Now())
		if err != nil || f == nil || f.PostID != 4 || f.Received != 0 {
			t.Fatal(f, err)
		}
		if err := db.Checkpoint(ctx, *f, "stage", runner.ArchivePartSize); err != nil {
			t.Fatal(err)
		}
		if err := db.FinishTransfer(ctx, *f, "stale", time.Time{}); !errors.Is(err, ErrChanged) {
			t.Fatal("committed stale transfer", err)
		}
		if err := db.Checkpoint(ctx, *f, "stale", runner.ArchivePartSize); !errors.Is(err, ErrChanged) {
			t.Fatal("advanced stale transfer", err)
		}
		f, err = db.NextTransfer(ctx, 0, time.Now())
		if err != nil || f.Received != runner.ArchivePartSize || f.PartID != "stage" {
			t.Fatal(f, err)
		}
		if err := db.FinishTransfer(ctx, *f, "", time.Now().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if pending, err := db.HasPending(ctx, chatID); err != nil || !pending {
			t.Fatal("lost delayed transfer", err)
		}
		if _, err := db.Update(ctx, "example", Stats); err != nil {
			t.Fatal(err)
		}
		if err := db.CheckTransfer(ctx, *f); !errors.Is(err, ErrChanged) {
			t.Fatal("retained transfer on downgrade", err)
		}
		count := 0
		err = db.CleanParts(ctx, func(chat int64, token string) error {
			if chat != chatID || token != "stage" {
				t.Fatal(chat, token)
			}
			count++
			return nil
		})
		if err != nil || count != 1 {
			t.Fatal("discarded stage was not queued", count, err)
		}
	}
}

func TestHistoryRollbackAndCursorConflict(t *testing.T) {
	ctx := t.Context()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "test.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tr, err := db.Track(ctx, chatID, "Example", Content)
	if err != nil {
		t.Fatal(err)
	}
	tr.Before, tr.Newest = 23, 45
	if err := db.SaveSnapshot(ctx, tr, &runner.ChannelDetails{}, nil, runner.ArchivePage{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	page := runner.ArchivePage{Posts: []runner.ArchivePost{{ID: 22, Content: &runner.PostContent{Text: "x"}}, {ID: 21}}}
	if err := db.SaveHistory(ctx, tr, 45, 21, page, time.Now()); err == nil {
		t.Fatal("committed incomplete history")
	}
	if ids, err := db.CheckIDs(ctx, chatID, 100); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	page.Posts[1].Content = &runner.PostContent{}
	if err := db.SaveHistory(ctx, tr, 45, 21, page, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveHistory(ctx, tr, 45, 17, page, time.Now()); !errors.Is(err, ErrChanged) {
		t.Fatal("accepted stale cursor", err)
	}
	tr, err = db.Lookup(ctx, "Example")
	if err != nil || tr.Before != 21 || tr.Newest != 45 {
		t.Fatal(tr, err)
	}
}
