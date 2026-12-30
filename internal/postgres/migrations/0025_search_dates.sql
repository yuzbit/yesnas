-- when a file was put on the storage, and when a photo or video was taken (0 when it does not say); NULL means not looked at yet
ALTER TABLE search ADD COLUMN added bigint, ADD COLUMN taken bigint;
CREATE INDEX search_undated ON search (mtime DESC) WHERE added IS NULL AND NOT dir;
