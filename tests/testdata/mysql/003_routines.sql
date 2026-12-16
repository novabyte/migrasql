-- +migrate Up
CREATE PROCEDURE add_widgets(IN n INT)
BEGIN
    DECLARE i INT DEFAULT 0;
    WHILE i < n DO
        SET i = i + 1;
        IF i > 1 THEN
            INSERT INTO widgets (id, name) VALUES (100 + i, CASE WHEN i > 2 THEN 'many' ELSE 'two' END);
        END IF;
    END WHILE;
END;

CREATE TRIGGER widgets_name_trim BEFORE INSERT ON widgets
FOR EACH ROW
BEGIN
    SET NEW.name = TRIM(NEW.name);
END;

CREATE EVENT widgets_cleanup ON SCHEDULE EVERY 1 DAY DISABLE
DO DELETE FROM widgets WHERE id < 0;

ALTER EVENT widgets_cleanup
DO
BEGIN
    DELETE FROM widgets WHERE id < 0;
    UPDATE widgets SET name = TRIM(name) WHERE name <> TRIM(name);
END;

-- +migrate Down
DROP EVENT widgets_cleanup;
DROP TRIGGER widgets_name_trim;
DROP PROCEDURE add_widgets;
