package stats

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"clit/internal/runner"
)

func TestArchiveModesAndRevisions(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "archive.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := time.Unix(1800000000, 0)
	n := 12
	channel := &runner.ChannelDetails{Kind: "channel", Participants: &n}
	content := &runner.PostContent{Text: "A", MediaID: 88, Media: &runner.Media{Kind: "photo", Size: 99}, Downloadable: true,
		Links: []string{"https://example.org"}}
	page := runner.ArchivePage{Posts: []runner.ArchivePost{{ID: 7, Views: &n, Content: content, ReactionCounts: map[string]int{"🎉": 3}}}}
	check := func(want int, query string) {
		t.Helper()
		var value int
		if err := s.db.QueryRow(query).Scan(&value); err != nil || value != want {
			t.Fatal(query, value, err)
		}
	}
	tr, err := s.Track(ctx, chatID, "Sample", Stats)
	if err != nil {
		t.Fatal(err)
	}
	save := func() {
		t.Helper()
		at = at.Add(time.Hour)
		if err := s.SaveSnapshot(ctx, tr, channel, nil, page, at); err != nil {
			t.Fatal(err)
		}
	}
	update := func(mode string) {
		t.Helper()
		old := tr
		tr, err = s.Update(ctx, "Sample", mode)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveSnapshot(ctx, old, channel, nil, page, at.Add(time.Second)); !errors.Is(err, ErrChanged) {
			t.Fatal(err)
		}
	}
	save()
	check(1, "SELECT count(*) FROM post_stats WHERE forwards IS NULL AND views=12 AND json_extract(reaction_counts,'$.🎉')=3")
	check(0, "SELECT count(*) FROM post_versions")
	check(0, "SELECT count(*) FROM media_files")
	update(Content)
	save()
	save()
	content.Text = "B"
	save()
	content.Text = "A"
	save()
	check(3, "SELECT count(*) FROM post_versions")
	check(0, "SELECT count(*) FROM media_files")
	update(Full)
	save()
	file, err := s.NextTransfer(ctx, 0, at)
	if err != nil || file == nil || file.PostID != 7 || file.MediaID != 88 {
		t.Fatal(file, err)
	}
	update(Stats)
	if err := s.FinishTransfer(ctx, *file, "old", at); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	update(Full)
	save()
	file, err = s.NextTransfer(ctx, chatID, at)
	if err != nil || file == nil {
		t.Fatal(file, err)
	}
	if err := s.FinishTransfer(ctx, *file, "saved", at); err != nil {
		t.Fatal(err)
	}
	save()
	content.MediaID = 89
	save()
	check(4, "SELECT count(*) FROM post_versions")
	check(2, "SELECT count(*) FROM media_files")
	if ids, err := s.CheckIDs(ctx, chatID, 100); err != nil || len(ids) != 1 || ids[0] != 7 {
		t.Fatal(ids, err)
	}
	page = runner.ArchivePage{Deleted: []int{7}}
	save()
	if _, err := s.Untrack(ctx, "Sample"); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveSnapshot(ctx, tr, channel, nil, page, at.Add(time.Hour)); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	check(1, "SELECT count(*) FROM posts WHERE deleted_at IS NOT NULL")
	check(4, "SELECT count(*) FROM post_versions")
	check(1, "SELECT count(*) FROM media_files WHERE path='saved'")
	check(0, "SELECT count(*) FROM media_files WHERE path IS NULL")
	check(10, "SELECT count(*) FROM channel_samples WHERE subscribers=12")
}

func TestSnapshotRollback(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "archive.sqlite"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg, err := s.Track(ctx, chatID, "Sample", Full)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Newest = 10
	err = s.SaveSnapshot(ctx, cfg, &runner.ChannelDetails{}, nil, runner.ArchivePage{Posts: []runner.ArchivePost{
		{ID: 10, Content: &runner.PostContent{Text: "first"}}, {ID: 8},
	}}, time.Now())
	if err == nil {
		t.Fatal("committed incomplete content")
	}
	got, err := s.Lookup(ctx, "@Sample")
	if err != nil || got.Newest != 0 {
		t.Fatal(got, err)
	}
	c, err := s.Coverage(ctx)
	if err != nil || len(c) > 0 {
		t.Fatal(c, err)
	}
}
