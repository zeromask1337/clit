package stats

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"clit/internal/runner"
)

// Recheck the least recently seen posts first. A bounded pass can eventually
// observe edits and removals long after a post leaves the first history page.
func (s *Store) CheckIDs(ctx context.Context, chat int64, limit int) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT post_id FROM posts WHERE chat_id=? AND deleted_at IS NULL
		ORDER BY checked_at, post_id LIMIT ?`, chat, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func requireChange(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrChanged
	}
	return nil
}

// Commit counters, any available admin report, content and pagination as a
// unit. A stale service process cannot write data under a previous policy.
func (s *Store) SaveSnapshot(ctx context.Context, t Tracking, details *runner.ChannelDetails, report *runner.ChannelStats, page runner.ArchivePage, at time.Time) error {
	if t.Chat == 0 || details == nil || !ValidMode(t.Archive) || (t.Revision == "" && t.Archive != Stats) {
		return errors.New("invalid archive snapshot")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if t.Revision != "" {
		if err := requireChange(tx.ExecContext(ctx, `UPDATE tracked_channels SET newest_id=max(newest_id,?),
			before_id=CASE WHEN before_id=0 THEN ? ELSE min(before_id,?) END
			WHERE chat_id=? AND revision=? AND archive=?`, t.Newest, t.Before, t.Before, t.Chat, t.Revision, t.Archive)); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO channel_samples(chat_id,saved_at,subscribers,can_view_stats)
		VALUES(?,?,?,?) ON CONFLICT DO UPDATE SET subscribers=excluded.subscribers,can_view_stats=excluded.can_view_stats`, t.Chat, at.Unix(), details.Participants, details.CanViewStats)
	if err != nil {
		return err
	}
	if report != nil {
		if err := saveReport(ctx, tx, t.Chat, report, at); err != nil {
			return err
		}
	}
	if err := savePage(ctx, tx, t, page, at.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveHistory advances the cursor and queues media together. A history page
// isn't a new subscriber observation or a fresh admin report.
func (s *Store) SaveHistory(ctx context.Context, t Tracking, newest, before int, page runner.ArchivePage, at time.Time) error {
	if t.Revision == "" || !ValidMode(t.Archive) || newest < t.Newest ||
		before == 0 || before < -1 || before > t.Before || (before == t.Before && newest == t.Newest) {
		return errors.New("invalid history progress")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireChange(tx.ExecContext(ctx, `UPDATE tracked_channels SET newest_id=?,before_id=?
		WHERE chat_id=? AND revision=? AND archive=? AND newest_id=? AND before_id=?`,
		newest, before, t.Chat, t.Revision, t.Archive, t.Newest, t.Before)); err != nil {
		return err
	}
	if err := savePage(ctx, tx, t, page, at.Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

func savePage(ctx context.Context, tx *sql.Tx, t Tracking, page runner.ArchivePage, at int64) error {
	for _, p := range page.Posts {
		if err := savePost(ctx, tx, t, p, at); err != nil {
			return err
		}
	}
	if t.Archive != Stats {
		for _, id := range page.Deleted {
			if _, err := tx.ExecContext(ctx, `UPDATE posts SET deleted_at=? WHERE chat_id=? AND post_id=? AND deleted_at IS NULL`, at, t.Chat, id); err != nil {
				return err
			}
			if err := removePending(ctx, tx, t.Chat, id, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func savePost(ctx context.Context, tx *sql.Tx, t Tracking, p runner.ArchivePost, at int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO posts(chat_id,post_id,published_at,grouped_id,checked_at)
		VALUES(?,?,?,?,?) ON CONFLICT DO UPDATE SET checked_at=excluded.checked_at,deleted_at=NULL`,
		t.Chat, p.ID, p.Date, p.GroupedID, at)
	if err != nil {
		return err
	}
	var counts *string
	if p.ReactionCounts != nil {
		b, err := json.Marshal(p.ReactionCounts)
		if err != nil {
			return err
		}
		raw := string(b)
		counts = &raw
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO post_stats(chat_id,kind,post_id,views,forwards,reactions,comments,reaction_counts,saved_at)
		VALUES(?,'message',?,?,?,?,?,?,?) ON CONFLICT DO UPDATE SET
		views=coalesce(excluded.views,views),forwards=coalesce(excluded.forwards,forwards),
		reactions=coalesce(excluded.reactions,reactions),comments=excluded.comments,reaction_counts=excluded.reaction_counts`,
		t.Chat, p.ID, p.Views, p.Forwards, p.Reactions, p.Comments, counts, at)
	if err != nil || t.Archive == Stats {
		return err
	}
	c := p.Content
	if c == nil {
		return errors.New("missing archive post content")
	}
	links, err := json.Marshal(c.Links)
	if err != nil {
		return err
	}
	var media *string
	if c.Media != nil {
		b, err := json.Marshal(c.Media)
		if err != nil {
			return err
		}
		raw := string(b)
		media = &raw
	}
	// Compare only the most recent revision, so A -> B -> A records three
	// versions while replaying an unchanged page records just one.
	_, err = tx.ExecContext(ctx, `INSERT INTO post_versions(chat_id,post_id,saved_at,edited_at,text,links,media,media_id)
		SELECT ?1,?2,?3,?4,?5,?6,?7,?8 WHERE NOT EXISTS (
			SELECT 1 FROM (SELECT * FROM post_versions WHERE chat_id=?1 AND post_id=?2 ORDER BY version DESC LIMIT 1)
			WHERE edited_at=?4 AND text=?5 AND links=?6 AND media IS ?7 AND media_id=?8)`,
		t.Chat, p.ID, at, c.EditedAt, c.Text, string(links), media, c.MediaID)
	if err != nil || t.Archive != Full {
		return err
	}
	var wanted int64
	if c.Downloadable && c.Media != nil && c.Media.Size > 0 {
		wanted = c.MediaID
	}
	if err := removePending(ctx, tx, t.Chat, p.ID, wanted); err != nil {
		return err
	}
	if wanted != 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO media_files(chat_id,post_id,media_id,size,retry_at) VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING`, t.Chat, p.ID, wanted, c.Media.Size, at)
	}
	return err
}

func removePending(ctx context.Context, tx *sql.Tx, chat int64, id int, keep int64) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM media_files WHERE chat_id=? AND post_id=? AND media_id<>? AND path IS NULL", chat, id, keep)
	return err
}
