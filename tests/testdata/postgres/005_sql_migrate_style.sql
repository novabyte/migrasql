-- +migrate Up
-- +migrate StatementBegin
DO $body$
BEGIN
    UPDATE widgets SET name = upper(name) WHERE id = 3;
END
$body$;
-- +migrate StatementEnd

-- +migrate Down
UPDATE widgets SET name = 'joinedstring' WHERE id = 3;
