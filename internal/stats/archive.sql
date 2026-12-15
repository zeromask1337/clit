-- Version 2. A poll or an import never enrolls a channel. Removing a
-- subscription leaves all observations, revisions and media intact.
CREATE TABLE tracked_channels (
    chat_id INTEGER PRIMARY KEY,
    username TEXT NOT NULL COLLATE NOCASE,
    archive TEXT NOT NULL CHECK (archive IN ('stats', 'content', 'full')),
    revision TEXT NOT NULL,
    newest_id INTEGER NOT NULL DEFAULT 0,
    before_id INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX tracked_name ON tracked_channels(username) WHERE username <> '';

CREATE TABLE channel_samples (
    chat_id INTEGER NOT NULL,
    saved_at INTEGER NOT NULL,
    subscribers INTEGER,
    can_view_stats INTEGER NOT NULL,
    PRIMARY KEY (chat_id, saved_at)
) WITHOUT ROWID;

-- Public counters can be absent. Preserve the difference between unknown
-- and zero, including when a public and an admin sample overlap.
ALTER TABLE post_stats RENAME TO post_stats_v1;
CREATE TABLE post_stats (
    chat_id INTEGER NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('message', 'story')),
    post_id INTEGER NOT NULL CHECK (post_id > 0),
    views INTEGER,
    forwards INTEGER,
    reactions INTEGER,
    comments INTEGER,
    reaction_counts TEXT,
    saved_at INTEGER NOT NULL,
    PRIMARY KEY (chat_id, kind, post_id, saved_at)
) WITHOUT ROWID;
INSERT INTO post_stats(chat_id,kind,post_id,views,forwards,reactions,saved_at)
    SELECT chat_id,kind,post_id,views,forwards,reactions,saved_at FROM post_stats_v1;
DROP TABLE post_stats_v1;

CREATE TABLE posts (
    chat_id INTEGER NOT NULL,
    post_id INTEGER NOT NULL CHECK (post_id > 0),
    published_at INTEGER NOT NULL,
    grouped_id INTEGER NOT NULL,
    checked_at INTEGER NOT NULL,
    deleted_at INTEGER,
    PRIMARY KEY (chat_id, post_id)
) WITHOUT ROWID;
CREATE INDEX check_posts ON posts(chat_id,checked_at,post_id) WHERE deleted_at IS NULL;

CREATE TABLE post_versions (
    version INTEGER PRIMARY KEY,
    chat_id INTEGER NOT NULL,
    post_id INTEGER NOT NULL,
    saved_at INTEGER NOT NULL,
    edited_at INTEGER NOT NULL,
    text TEXT NOT NULL,
    links TEXT NOT NULL,
    media TEXT,
    media_id INTEGER NOT NULL
);
CREATE INDEX recent_version ON post_versions(chat_id,post_id,version DESC);

-- NULL path means a pending transfer. A replaced file keeps its old row.
CREATE TABLE media_files (
    chat_id INTEGER NOT NULL,
    post_id INTEGER NOT NULL,
    media_id INTEGER NOT NULL,
    size INTEGER NOT NULL CHECK (size > 0),
    path TEXT,
    retry_at INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (chat_id, post_id, media_id)
) WITHOUT ROWID;
CREATE INDEX pending_media ON media_files(retry_at,chat_id,post_id DESC) WHERE path IS NULL;

CREATE TRIGGER cancel_downloads AFTER DELETE ON tracked_channels
BEGIN
    DELETE FROM media_files WHERE chat_id=OLD.chat_id AND path IS NULL;
END;
CREATE TRIGGER disable_downloads AFTER UPDATE OF archive ON tracked_channels WHEN NEW.archive <> 'full'
BEGIN
    DELETE FROM media_files WHERE chat_id=NEW.chat_id AND path IS NULL;
END;
