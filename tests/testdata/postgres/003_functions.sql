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

-- "begin" is a parameter name, not a block, because it is inside parentheses.
CREATE FUNCTION widget_between(begin integer, finish integer) RETURNS bigint
LANGUAGE sql
BEGIN ATOMIC
    SELECT count(*) FROM widgets WHERE id BETWEEN widget_between.begin AND widget_between.finish;
END;

CREATE VIEW widget_names AS SELECT id, name FROM widgets;

-- The ';' between the rule's actions is inside parentheses, so the rule stays one statement.
CREATE RULE widget_names_insert AS ON INSERT TO widget_names DO INSTEAD (
    INSERT INTO widgets (id, name) VALUES (NEW.id, NEW.name);
    INSERT INTO widgets (id, name) VALUES (NEW.id + 100, NEW.name)
);

-- +migrate Down
DROP VIEW widget_names;
DROP FUNCTION widget_between(integer, integer);
DROP FUNCTION widget_label(integer);
DROP FUNCTION widget_count();
