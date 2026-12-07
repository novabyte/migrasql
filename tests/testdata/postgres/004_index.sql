-- +migrate Up notransaction
CREATE INDEX CONCURRENTLY widgets_name_idx ON widgets (name);

-- +migrate Down notransaction
DROP INDEX CONCURRENTLY widgets_name_idx;
