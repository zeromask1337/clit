package stats

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"clit/internal/runner"
)

type Transfer struct {
	Chat, MediaID, Size int64
	PostID              int
	Revision            string
	PartID              string
	Received            int64
}

// A zero chat selects the next download from the entire tracking list.
func (s *Store) NextTransfer(ctx context.Context, chat int64, now time.Time) (*Transfer, error) {
	var f Transfer
	err := s.db.QueryRowContext(ctx, `SELECT m.chat_id,m.post_id,m.media_id,m.size,t.revision,m.part_id,m.received
		FROM media_files m JOIN tracked_channels t ON t.chat_id=m.chat_id
		WHERE m.path IS NULL AND t.archive='full' AND m.retry_at<=? AND (?=0 OR m.chat_id=?)
		ORDER BY m.retry_at,m.chat_id,m.post_id DESC LIMIT 1`, now.Unix(), chat, chat).
		Scan(&f.Chat, &f.PostID, &f.MediaID, &f.Size, &f.Revision, &f.PartID, &f.Received)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &f, err
}

// All state transitions compare the observed offset. A stale response from a
// concurrent collector cannot advance, roll back or publish a different file.
const currentTransfer = ` WHERE chat_id=? AND post_id=? AND media_id=? AND size=? AND path IS NULL
	AND part_id=? AND received=? AND EXISTS (
	SELECT 1 FROM tracked_channels WHERE chat_id=media_files.chat_id AND archive='full' AND revision=?)`

func (f Transfer) key() []any {
	return []any{f.Chat, f.PostID, f.MediaID, f.Size, f.PartID, f.Received, f.Revision}
}

func (s *Store) CheckTransfer(ctx context.Context, f Transfer) error {
	var one int
	err := s.db.QueryRowContext(ctx, "SELECT 1 FROM media_files"+currentTransfer, f.key()...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrChanged
	}
	return err
}

func (s *Store) Checkpoint(ctx context.Context, f Transfer, partID string, received int64) error {
	if received == 0 && partID != "" || received != 0 && (partID == "" || received >= f.Size ||
		received != f.Received+runner.ArchivePartSize || f.PartID != "" && f.PartID != partID) {
		return errors.New("invalid download checkpoint")
	}
	return requireChange(s.db.ExecContext(ctx, "UPDATE media_files SET part_id=?,received=?"+currentTransfer,
		append([]any{partID, received}, f.key()...)...))
}

// Retrying preserves the last synced range. Only completion clears it.
func (s *Store) FinishTransfer(ctx context.Context, f Transfer, path string, retry time.Time) error {
	if path == "" {
		return requireChange(s.db.ExecContext(ctx, "UPDATE media_files SET retry_at=?"+currentTransfer,
			append([]any{retry.Unix()}, f.key()...)...))
	}
	return requireChange(s.db.ExecContext(ctx, "UPDATE media_files SET path=?,retry_at=0,part_id='',received=0"+currentTransfer,
		append([]any{path}, f.key()...)...))
}

func (s *Store) HasPending(ctx context.Context, chat int64) (bool, error) {
	var pending bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM media_files WHERE chat_id=? AND path IS NULL)", chat).Scan(&pending)
	return pending, err
}

// Retire staging files only after the transaction removing their checkpoint
// has committed. A failed cleanup stays queued for the next run.
func (s *Store) CleanParts(ctx context.Context, remove func(int64, string) error) error {
	for {
		var chat int64
		var token string
		err := s.db.QueryRowContext(ctx, "SELECT chat_id,part_id FROM discarded_parts LIMIT 1").Scan(&chat, &token)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := remove(chat, token); err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM discarded_parts WHERE part_id=?", token); err != nil {
			return err
		}
	}
}

type Progress struct {
	Chat            int64 `json:"chat"`
	HistoryComplete bool  `json:"history_complete"`
	Posts           int   `json:"posts"`
	Files           int   `json:"files"`
	Pending         int   `json:"pending_files"`
	Saved           int64 `json:"saved_bytes"`
	Total           int64 `json:"total_bytes"`
}

// Progress reports only discovered media. Cursors and estimates are separate
// from analytics coverage, including in archives without admin reports.
func (s *Store) Progress(ctx context.Context) ([]Progress, error) {
	out := []Progress{}
	if s.version == 1 {
		return out, nil
	}
	received := "0"
	if s.version >= 3 {
		received = "m.received"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT t.chat_id,t.before_id=-1,
	    (SELECT count(*) FROM posts p WHERE p.chat_id=t.chat_id),
	    count(m.path),count(m.post_id)-count(m.path),
	    coalesce(sum(CASE WHEN m.path IS NULL THEN `+received+` ELSE m.size END),0),coalesce(sum(m.size),0)
	    FROM tracked_channels t LEFT JOIN media_files m ON m.chat_id=t.chat_id
	    GROUP BY t.chat_id ORDER BY t.chat_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p Progress
		if err := rows.Scan(&p.Chat, &p.HistoryComplete, &p.Posts, &p.Files, &p.Pending, &p.Saved, &p.Total); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
