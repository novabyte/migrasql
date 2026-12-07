-- +migrate Up
CREATE TABLE widget_log (widget_id INTEGER NOT NULL, note TEXT NOT NULL);

CREATE TRIGGER widgets_log AFTER INSERT ON widgets
BEGIN
    INSERT INTO widget_log (widget_id, note) VALUES (NEW.id, 'added; ' || CASE WHEN NEW.id > 1 THEN 'later' ELSE 'first' END);
END;

-- +migrate Down
DROP TRIGGER widgets_log;
DROP TABLE widget_log;
