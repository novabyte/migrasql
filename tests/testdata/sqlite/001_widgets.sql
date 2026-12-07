-- +migrate Up
CREATE TABLE widgets (
    id INTEGER PRIMARY KEY,
    name VARCHAR(50) NOT NULL -- the display name
);

-- +migrate Down
DROP TABLE widgets;
