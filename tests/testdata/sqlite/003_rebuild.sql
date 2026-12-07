-- +migrate Up notransaction
PRAGMA foreign_keys = OFF;
BEGIN;
CREATE TABLE widgets_new (
    id INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    size INTEGER NOT NULL DEFAULT 0
);
INSERT INTO widgets_new (id, name) SELECT id, name FROM widgets;
DROP TABLE widgets;
ALTER TABLE widgets_new RENAME TO widgets;
COMMIT;
PRAGMA foreign_keys = ON;

-- +migrate Down
ALTER TABLE widgets DROP COLUMN size;
