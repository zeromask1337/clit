package stats

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Transfer struct {
	Chat, MediaID, Size int64
	PostID              int
	Revision            string
}

// A zero chat selects the next download from the entire tracking list.
func (s *Store) NextTransfer(ctx context.Context, chat int64, now time.Time) (*Transfer, error) {
	var f Transfer
	err := s.db.QueryRowContext(ctx, `SELECT m.chat_id,m.post_id,m.media_id,m.size,t.revision
		FROM media_files m JOIN tracked_channels t ON t.chat_id=m.chat_id
		WHERE m.path IS NULL AND t.archive='full' AND m.retry_at<=? AND (?=0 OR m.chat_id=?)
		ORDER BY m.retry_at,m.chat_id,m.post_id DESC LIMIT 1`, now.Unix(), chat, chat).Scan(&f.Chat, &f.PostID, &f.MediaID, &f.Size, &f.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

// Keep failed downloads queued. Updating a removed or replaced job must
// never attach a file to a different post revision.
func (s *Store) FinishTransfer(ctx context.Context, f Transfer, path string, retry time.Time) error {
	var next int64
	if !retry.IsZero() {
		next = retry.Unix()
	}
	return requireChange(s.db.ExecContext(ctx, `UPDATE media_files SET path=NULLIF(?,''),retry_at=?
		WHERE chat_id=? AND post_id=? AND media_id=? AND path IS NULL AND EXISTS (
			SELECT 1 FROM tracked_channels WHERE chat_id=? AND archive='full' AND revision=?)`,
		path, next, f.Chat, f.PostID, f.MediaID, f.Chat, f.Revision))
}
