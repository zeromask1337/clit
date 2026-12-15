-- Version 3. Only synced ranges are checkpointed. Completed v2 files remain
-- untouched. A queue deletion also retires any private staging file.
ALTER TABLE media_files ADD COLUMN received INTEGER NOT NULL DEFAULT 0 CHECK(received >= 0 AND received < size);
ALTER TABLE media_files ADD COLUMN part_id TEXT NOT NULL DEFAULT '';
CREATE TABLE discarded_parts (
    chat_id INTEGER NOT NULL,
    part_id TEXT PRIMARY KEY
) WITHOUT ROWID;
CREATE TRIGGER discard_transfer AFTER DELETE ON media_files WHEN OLD.part_id <> ''
BEGIN
    INSERT OR IGNORE INTO discarded_parts VALUES(OLD.chat_id, OLD.part_id);
END;
CREATE TRIGGER retire_transfer AFTER UPDATE OF part_id ON media_files
WHEN OLD.part_id <> '' AND OLD.part_id <> NEW.part_id
BEGIN
    INSERT OR IGNORE INTO discarded_parts VALUES(OLD.chat_id, OLD.part_id);
END;
