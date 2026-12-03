-- +migrate Up
CREATE TABLE users (
    id bigint PRIMARY KEY, -- the key
    name text NOT NULL
);

-- +migrate Down
DROP TABLE users;
