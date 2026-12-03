-- +migrate Up
CREATE FUNCTION add(a integer, b integer) RETURNS integer AS $$
BEGIN
    RETURN a + b; -- kept inside the function body
END;
$$ LANGUAGE plpgsql;
INSERT INTO users (id, name) VALUES (1, 'semi;colon');
