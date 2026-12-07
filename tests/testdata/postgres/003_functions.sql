-- +migrate Up
CREATE FUNCTION widget_count() RETURNS bigint AS $$
BEGIN
    RETURN (SELECT count(*) FROM widgets); -- semicolons in the body are kept
END;
$$ LANGUAGE plpgsql;

CREATE FUNCTION widget_label(n integer) RETURNS text
LANGUAGE sql
BEGIN ATOMIC
    SELECT CASE WHEN n > 1 THEN 'many' ELSE 'one' END;
END;

-- +migrate Down
DROP FUNCTION widget_label(integer);
DROP FUNCTION widget_count();
