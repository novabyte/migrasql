-- +migrate Up
CREATE TABLE widgets (
    id integer PRIMARY KEY,
    name varchar(50) NOT NULL -- the display name
);

-- +migrate Down
DROP TABLE widgets;
