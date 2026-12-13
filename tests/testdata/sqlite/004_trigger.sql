-- +migrate Up
CREATE TABLE widget_log (widget_id INTEGER NOT NULL, note TEXT NOT NULL, [end] TEXT);

-- [end] is a column name, not the end of the trigger body.
CREATE TRIGGER widgets_log AFTER INSERT ON widgets
BEGIN
    INSERT INTO widget_log (widget_id, note, [end]) VALUES (NEW.id, 'added; ' || CASE WHEN NEW.id > 1 THEN 'later' ELSE 'first' END, 'done');
    UPDATE widget_log SET [end] = [end] || '!' WHERE widget_id = NEW.id;
END;

-- +migrate Down
DROP TRIGGER widgets_log;
DROP TABLE widget_log;
