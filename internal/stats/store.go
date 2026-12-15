// Package stats archives Telegram measurements and optional TGStat history.
package stats

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"clit/internal/runner"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

//go:embed archive.sql
var archiveSchema string

//go:embed transfers.sql
var transferSchema string

const applicationID = 0x434c4954 // CLIT

type Store struct {
	db      *sql.DB
	version int
}

func (s *Store) Close() error { return s.db.Close() }

// Open reserves a new database with private permissions before SQLite sees
// the path. Only an empty file or an existing clit archive may be written.
func Open(ctx context.Context, path string, readOnly bool) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	mode := "ro"
	if !readOnly {
		mode = "rw"
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err == nil {
			if err := f.Close(); err != nil {
				return nil, err
			}
		} else if !os.IsExist(err) {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("use a private regular SQLite file (mode 0600)")
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode + "&_pragma=busy_timeout(5000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.initSchema(ctx, readOnly, info.Size() == 0); err != nil {
		db.Close()
		return nil, fmt.Errorf("open stats archive: %w", err)
	}
	return s, nil
}

func (s *Store) initSchema(ctx context.Context, readOnly, empty bool) error {
	db := s.db
	var id, version int
	if err := db.QueryRowContext(ctx, "PRAGMA application_id").Scan(&id); err != nil {
		return err
	}
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	create := !readOnly && empty && id == 0 && version == 0
	if !create && (id != applicationID || version < 1 || version > 3) {
		return errors.New("not a supported clit statistics archive")
	}
	if readOnly {
		s.version = version
		return nil
	}
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return err
	}
	s.version = 3
	if version == 3 {
		return nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if create {
		if _, err := tx.ExecContext(ctx, schema+fmt.Sprintf("PRAGMA application_id=%d;", applicationID)); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, archiveSchema); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, transferSchema+"PRAGMA user_version=3;"); err != nil {
		return err
	}
	return tx.Commit()
}

// SaveTelegram commits the complete poll in one transaction. Replaying a
// reporting period replaces its figures, never a different period.
func (s *Store) SaveTelegram(ctx context.Context, chat int64, stats *runner.ChannelStats, at time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveReport(ctx, tx, chat, stats, at); err != nil {
		return err
	}
	return tx.Commit()
}

func saveReport(ctx context.Context, tx *sql.Tx, chat int64, stats *runner.ChannelStats, at time.Time) error {
	if chat == 0 || stats == nil || len(stats.Metrics) == 0 || stats.MinDate <= 0 || stats.MaxDate < stats.MinDate {
		return errors.New("missing or invalid Telegram statistics")
	}
	saveMetric := func(name string, current float64, previous any) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO period_stats
			(chat_id,kind,period_start,period_end,metric,current,previous,saved_at) VALUES (?,?,?,?,?,?,?,?)
			ON CONFLICT DO UPDATE SET current=excluded.current,previous=excluded.previous,saved_at=excluded.saved_at
			WHERE excluded.saved_at >= period_stats.saved_at`,
			chat, stats.Kind, stats.MinDate, stats.MaxDate, name, current, previous, at.Unix())
		return err
	}
	for name, m := range stats.Metrics {
		if err := saveMetric(name, m.Current, m.Previous); err != nil {
			return err
		}
	}
	if n := stats.EnabledNotifications; n != nil {
		if err := saveMetric("notifications_enabled", n.Part, nil); err != nil {
			return err
		}
		if err := saveMetric("notifications_total", n.Total, nil); err != nil {
			return err
		}
	}
	if err := saveDaily(ctx, tx, chat, "telegram", stats.Daily, at); err != nil {
		return err
	}
	for _, p := range stats.Posts {
		if _, err := tx.ExecContext(ctx, `INSERT INTO post_stats
			(chat_id,kind,post_id,views,forwards,reactions,saved_at) VALUES (?,?,?,?,?,?,?)
			ON CONFLICT DO UPDATE SET views=excluded.views,forwards=excluded.forwards,reactions=excluded.reactions`,
			chat, p.Kind, p.ID, p.Views, p.Forwards, p.Reactions, at.Unix()); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) SaveTGStat(ctx context.Context, chat int64, points []runner.DailyStat, at time.Time) error {
	if chat == 0 || len(points) == 0 {
		return errors.New("no TGStat daily data to import")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := saveDaily(ctx, tx, chat, "tgstat", points, at); err != nil {
		return err
	}
	return tx.Commit()
}

func saveDaily(ctx context.Context, tx *sql.Tx, chat int64, source string, points []runner.DailyStat, at time.Time) error {
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO daily_stats
		(chat_id,source,graph,series,day,value,saved_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT DO UPDATE SET value=excluded.value,saved_at=excluded.saved_at
		WHERE excluded.saved_at >= daily_stats.saved_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range points {
		if _, err := stmt.ExecContext(ctx, chat, source, d.Graph, d.Series, d.Day, d.Value, at.Unix()); err != nil {
			return err
		}
	}
	return nil
}

type Coverage struct {
	Chat        int64  `json:"chat"`
	Source      string `json:"source"`
	FirstDay    string `json:"first_day,omitempty"`
	LastDay     string `json:"last_day,omitempty"`
	DailyPoints int    `json:"daily_points"`
	Periods     int    `json:"periods"`
	PostSamples int    `json:"post_samples"`
	LastSaved   int64  `json:"last_saved"`
}

func (s *Store) Coverage(ctx context.Context) ([]Coverage, error) {
	var samples string
	if s.version >= 2 {
		samples = ` UNION ALL
		  SELECT chat_id,'telegram',date(min(saved_at),'unixepoch'),date(max(saved_at),'unixepoch'),0,0,0,max(saved_at)
		  FROM channel_samples GROUP BY chat_id`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT chat_id, source, coalesce(min(first_day),''), coalesce(max(last_day),''),
		sum(points),sum(periods),sum(posts),max(saved_at) FROM (
		  SELECT chat_id,source,min(day) first_day,max(day) last_day,count(*) points,0 periods,0 posts,max(saved_at) saved_at
		  FROM daily_stats GROUP BY chat_id,source
		  UNION ALL
		  SELECT chat_id,'telegram',NULL,NULL,0,1,0,max(saved_at) FROM period_stats GROUP BY chat_id,period_start,period_end
		  UNION ALL
		  SELECT chat_id,'telegram',NULL,NULL,0,0,count(*),max(saved_at) FROM post_stats GROUP BY chat_id
		`+samples+`) GROUP BY chat_id, source ORDER BY chat_id,source`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Coverage{}
	for rows.Next() {
		var c Coverage
		if err := rows.Scan(&c.Chat, &c.Source, &c.FirstDay, &c.LastDay, &c.DailyPoints, &c.Periods, &c.PostSamples, &c.LastSaved); err != nil {
			return nil, err
		}
		result = append(result, c)
	}
	return result, rows.Err()
}
