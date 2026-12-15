package stats

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"clit/internal/runner"
)

const (
	Stats   = "stats"
	Content = "content"
	Full    = "full"
)

var (
	ErrNotTracked = errors.New("channel is not tracked")
	ErrChanged    = errors.New("tracking changed during collection")
)

// The revision changes on each configuration change, including removing
// and re-adding the same ID. Don't let an old poll commit after an opt-out.
type Tracking struct {
	Chat     int64  `json:"chat"`
	Username string `json:"username,omitempty"`
	Archive  string `json:"archive"`
	Revision string `json:"-"`
	Newest   int    `json:"-"`
	Before   int    `json:"-"`
}

const trackingFields = "chat_id,username,archive,revision,newest_id,before_id"

func scanTracking(row interface{ Scan(...any) error }) (Tracking, error) {
	var t Tracking
	err := row.Scan(&t.Chat, &t.Username, &t.Archive, &t.Revision, &t.Newest, &t.Before)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotTracked
	}
	return t, err
}

func (s *Store) List(ctx context.Context) ([]Tracking, error) {
	out := []Tracking{}
	if s.version == 1 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+trackingFields+" FROM tracked_channels ORDER BY chat_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanTracking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) Lookup(ctx context.Context, target string) (Tracking, error) {
	if !runner.ValidChannelTarget(target) || s.version == 1 {
		return Tracking{}, ErrNotTracked
	}
	query := "SELECT " + trackingFields + " FROM tracked_channels WHERE "
	if id, err := strconv.ParseInt(target, 10, 64); err == nil {
		return scanTracking(s.db.QueryRowContext(ctx, query+"chat_id=?", id))
	}
	return scanTracking(s.db.QueryRowContext(ctx, query+"username=?", strings.TrimPrefix(target, "@")))
}

func ValidMode(mode string) bool {
	return mode == Stats || mode == Content || mode == Full
}

func (s *Store) Track(ctx context.Context, chat int64, name, mode string) (Tracking, error) {
	name = strings.TrimPrefix(name, "@")
	if !runner.ValidChannelTarget(strconv.FormatInt(chat, 10)) || !ValidMode(mode) ||
		name != "" && !runner.ValidChannelTarget("@"+name) {
		return Tracking{}, errors.New("invalid channel or archive mode")
	}
	t, err := scanTracking(s.db.QueryRowContext(ctx, `INSERT INTO tracked_channels(chat_id,username,archive,revision)
		VALUES(?,?,?,?) ON CONFLICT DO NOTHING RETURNING `+trackingFields, chat, name, mode, rand.Text()))
	if errors.Is(err, ErrNotTracked) {
		t, err = s.Lookup(ctx, strconv.FormatInt(chat, 10))
		if errors.Is(err, ErrNotTracked) {
			return Tracking{}, errors.New("username already tracked under a different ID, check stats list")
		}
		if err == nil && t.Archive != mode {
			return Tracking{}, errors.New("already tracked, use stats update to change the archive mode")
		}
	}
	return t, err
}

func (s *Store) Update(ctx context.Context, target, mode string) (Tracking, error) {
	if !ValidMode(mode) {
		return Tracking{}, errors.New("invalid archive mode")
	}
	t, err := s.Lookup(ctx, target)
	if err != nil || t.Archive == mode {
		return t, err
	}
	// Revisit older posts when additional kinds of data are requested.
	backfill := mode == Full || t.Archive == Stats
	return scanTracking(s.db.QueryRowContext(ctx, `UPDATE tracked_channels SET archive=?,revision=?,
		before_id=CASE WHEN ? THEN 0 ELSE before_id END
		WHERE chat_id=? AND revision=? RETURNING `+trackingFields, mode, rand.Text(), backfill, t.Chat, t.Revision))
}

func (s *Store) Untrack(ctx context.Context, target string) (Tracking, error) {
	t, err := s.Lookup(ctx, target)
	if err != nil {
		return Tracking{}, err
	}
	return scanTracking(s.db.QueryRowContext(ctx, "DELETE FROM tracked_channels WHERE chat_id=? AND revision=? RETURNING "+trackingFields, t.Chat, t.Revision))
}
