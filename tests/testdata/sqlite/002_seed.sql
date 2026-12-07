-- +migrate Up
INSERT INTO widgets (id, name) VALUES (1, 'it''s; a widget');

-- +migrate Down
DELETE FROM widgets WHERE id = 1;
