-- +migrate Up
INSERT INTO widgets (id, name) VALUES (1, 'it''s; a widget');
INSERT INTO widgets (id, name) VALUES (2, E'tab\there'), (3, 'joined'
    'string');

-- +migrate Down
DELETE FROM widgets WHERE id IN (1, 2, 3);
