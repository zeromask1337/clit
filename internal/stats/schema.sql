-- Each source owns its daily values. The next collection can correct a
-- partial day without losing dates that have disappeared from the feed.
CREATE TABLE daily_stats (
    chat_id INTEGER NOT NULL,
    source TEXT NOT NULL CHECK (source IN ('telegram', 'tgstat')),
    graph TEXT NOT NULL,
    series TEXT NOT NULL,
    day TEXT NOT NULL,
    value REAL NOT NULL,
    saved_at INTEGER NOT NULL,
    PRIMARY KEY (chat_id, source, graph, series, day)
) WITHOUT ROWID;

CREATE TABLE period_stats (
    chat_id INTEGER NOT NULL,
    kind TEXT NOT NULL,
    period_start INTEGER NOT NULL,
    period_end INTEGER NOT NULL,
    metric TEXT NOT NULL,
    current REAL NOT NULL,
    previous REAL,
    saved_at INTEGER NOT NULL,
    PRIMARY KEY (chat_id, period_start, period_end, metric)
) WITHOUT ROWID;

-- Counters are cumulative. Keep distinct observations of the same post.
CREATE TABLE post_stats (
    chat_id INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('message', 'story')),
    post_id INTEGER NOT NULL CHECK (post_id > 0),
    views INTEGER NOT NULL,
    forwards INTEGER NOT NULL,
    reactions INTEGER NOT NULL,
    saved_at INTEGER NOT NULL,
    PRIMARY KEY (chat_id, kind, post_id, saved_at)
) WITHOUT ROWID;
