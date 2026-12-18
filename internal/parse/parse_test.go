// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package parse

import "testing"

func TestParseDirectives(t *testing.T) {
	const unknown = `, want "Up", "Down", "StatementBegin" or "StatementEnd"`
	cases := []struct {
		name    string
		input   string
		want    Directive
		wantOK  bool
		wantErr string
	}{
		{name: "empty comment", input: "-- "},
		{name: "plain comment", input: "-- some comment."},
		{name: "empty block comment", input: "/* */"},
		{name: "line comment", input: "-- +migrate Up", want: Directive{Name: "Up"}, wantOK: true},
		{name: "hash comment", input: "# +migrate Down", want: Directive{Name: "Down"}, wantOK: true},
		{name: "comment without prefix", input: " +migrate Up", want: Directive{Name: "Up"}, wantOK: true},
		{name: "block comment", input: "/* +migrate Up notransaction */", want: Directive{Name: "Up", NoTransaction: true}, wantOK: true},
		{name: "block comment without spaces", input: "/*+migrate Down*/", want: Directive{Name: "Down"}, wantOK: true},
		{name: "direction in any case", input: "-- +migrate down", want: Directive{Name: "Down"}, wantOK: true},
		{name: "marker in any case", input: "-- +Migrate Up", want: Directive{Name: "Up"}, wantOK: true},
		{name: "upper case marker with notransaction", input: "# +MIGRATE down notransaction", want: Directive{Name: "Down", NoTransaction: true}, wantOK: true},
		{name: "upper case marker in a block comment", input: "/*+MIGRATE Down*/", want: Directive{Name: "Down"}, wantOK: true},
		{name: "notransaction", input: "-- +migrate Down notransaction", want: Directive{Name: "Down", NoTransaction: true}, wantOK: true},
		{name: "notransaction in any case with trailing text", input: "-- +migrate Up NoTransaction some text", want: Directive{Name: "Up", NoTransaction: true}, wantOK: true},
		{name: "trailing text", input: "-- +migrate Up some other text", want: Directive{Name: "Up"}, wantOK: true},
		{name: "statement begin", input: "-- +migrate statementbegin", want: Directive{Name: "StatementBegin"}, wantOK: true},
		{name: "statement end with trailing text", input: "# +migrate STATEMENTEND some text", want: Directive{Name: "StatementEnd"}, wantOK: true},
		{name: "statement begin has no notransaction option", input: "-- +migrate StatementBegin notransaction", want: Directive{Name: "StatementBegin"}, wantOK: true},
		{name: "missing direction", input: "-- +migrate", wantErr: `parse: missing direction after "+migrate"`},
		{name: "unknown direction", input: "-- +migrate Sideways", wantErr: `parse: unknown direction "Sideways" after "+migrate"` + unknown},
		{name: "direction with semicolon", input: "-- +migrate StatementEnd;", wantErr: `parse: unknown direction "StatementEnd;" after "+migrate"` + unknown},
		{name: "prose after a marker in any case", input: "-- +Migrate the data later", wantErr: `parse: unknown direction "the" after "+migrate"` + unknown},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, ok, err := ParseDirective(tt.input)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("ParseDirective(%q): got error %v, want %q", tt.input, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseDirective(%q): %v", tt.input, err)
			}
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("ParseDirective(%q): got %+v, %t, want %+v, %t", tt.input, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

// TestParse checks how input is split into statements, and the Body of each,
// or the error.
func TestParse(t *testing.T) {
	const delimiterError = " is not supported, write stored programs with ordinary ';' separators"
	cases := []struct {
		name   string
		input  string
		bodies []string
		err    string
	}{
		{
			name: "up and down sections",
			input: `
				-- +migrate Up

				CREATE TABLE IF NOT EXISTS users (
					create_time TIMESTAMPTZ NOT NULL DEFAULT now(),
					id          UUID        NOT NULL,

					PRIMARY KEY (id)
				);

				-- +migrate Down

				DROP TABLE IF EXISTS users;
			`,
			bodies: []string{
				"CREATE TABLE IF NOT EXISTS users ( create_time TIMESTAMPTZ NOT NULL DEFAULT now(), id UUID NOT NULL, PRIMARY KEY (id) )",
				"DROP TABLE IF EXISTS users",
			},
		}, {
			name:  "empty input",
			input: "",
		}, {
			name: "only comments",
			input: `
				-- +migrate Up
				-- some comment.
				-- +migrate Down
			`,
			bodies: []string{""},
		}, {
			name: "comments are not in the body",
			input: `
				/* +migrate Up notransaction */
				-- note
				CREATE INDEX CONCURRENTLY idx ON users (id);
				CREATE TABLE t ( -- the id
					id int );
				SELECT 1 -- , 2
				;
				SELECT /* columns */ a, /* nested /* comment */ */ b FROM t;
				/* +migrate Down */
				DROP INDEX idx;
			`,
			bodies: []string{
				"CREATE INDEX CONCURRENTLY idx ON users (id)",
				"CREATE TABLE t ( id int )",
				"SELECT 1",
				"SELECT a, b FROM t",
				"DROP INDEX idx",
			},
		}, {
			name:   "comment between adjacent tokens keeps a separator",
			input:  "SELECT a/**/b FROM t; SELECT 1 -/**/-1;",
			bodies: []string{"SELECT a b FROM t", "SELECT 1 - -1"},
		}, {
			name: "hash comments",
			input: `
				# +migrate Up
				# don't split this
				CREATE TABLE a (
					# the id, it's unique
					id int
				);
				# it's fine
				CREATE TABLE b (id int);
			`,
			bodies: []string{"CREATE TABLE a ( id int )", "CREATE TABLE b (id int)"},
		}, {
			name:   "postgres hash operators",
			input:  "SELECT 5 # 3, data #>> '{a}'\n#- '{b}' FROM t;\nSELECT 1;",
			bodies: []string{"SELECT 5 # 3, data #>> '{a}' #- '{b}' FROM t", "SELECT 1"},
		}, {
			name:   "hash comment after a carriage return",
			input:  "UPDATE users SET plan = 1\r# legacy accounts\rWHERE id < 5;",
			bodies: []string{"UPDATE users SET plan = 1 WHERE id < 5"},
		}, {
			name: "hints are kept",
			input: `
				/*!40101 SET NAMES utf8mb4 */;
				CREATE TABLE t (id int) ENGINE=InnoDB /*!50100 PARTITION BY HASH(id) PARTITIONS 4 */;
				CREATE TABLE u (id int) /*M!100301 PAGE_COMPRESSED=1 */;
				SELECT /*+ INDEX(t idx) */ a FROM t /* plain */;
			`,
			bodies: []string{
				"/*!40101 SET NAMES utf8mb4 */",
				"CREATE TABLE t (id int) ENGINE=InnoDB /*!50100 PARTITION BY HASH(id) PARTITIONS 4 */",
				"CREATE TABLE u (id int) /*M!100301 PAGE_COMPRESSED=1 */",
				"SELECT /*+ INDEX(t idx) */ a FROM t",
			},
		}, {
			name:   "operators and numbers stay intact",
			input:  "SELECT a::text FROM t WHERE x >= 10 AND y <> 2.5 AND z < -1;",
			bodies: []string{"SELECT a::text FROM t WHERE x >= 10 AND y <> 2.5 AND z < -1"},
		}, {
			name:   "string constants separated by a newline stay concatenated",
			input:  "SELECT 'a'\n'b';\nSELECT 'a' -- continued\n   'b';\nSELECT 'a' 'b';\nSELECT 'a'\nAS x;",
			bodies: []string{"SELECT 'a'\n'b'", "SELECT 'a'\n'b'", "SELECT 'a' 'b'", "SELECT 'a' AS x"},
		}, {
			name:   "carriage return line endings",
			input:  "-- +migrate Up\rSELECT 1; -- one\rSELECT 'a'\r'b';\r",
			bodies: []string{"SELECT 1", "SELECT 'a'\n'b'"},
		}, {
			name:   "quoted contents are kept",
			input:  "INSERT INTO t VALUES ('a  -- b\n  c', E'd\\'  e', \"x  y\");",
			bodies: []string{"INSERT INTO t VALUES ('a  -- b\n  c', E'd\\'  e', \"x  y\")"},
		}, {
			name:   "backtick identifiers",
			input:  "CREATE TABLE `a;b` (`my  table` int, `c--d` int, `it's` text, `e/*f` int, `g``h` int);\nSELECT 1;",
			bodies: []string{"CREATE TABLE `a;b` (`my  table` int, `c--d` int, `it's` text, `e/*f` int, `g``h` int)", "SELECT 1"},
		}, {
			name:   "dollar quotes",
			input:  "DO $$\nBEGIN\n  -- keep me\n  PERFORM 1;\nEND\n$$;\nSELECT a$b$, x$1, $$a$$ FROM t WHERE y = $1;",
			bodies: []string{"DO $$\nBEGIN\n  -- keep me\n  PERFORM 1;\nEND\n$$", "SELECT a$b$, x$1, $$a$$ FROM t WHERE y = $1"},
		}, {
			name:   "non-ascii dollar quote tag",
			input:  "DO $é$ BEGIN NULL; END $é$;\nSELECT 1;",
			bodies: []string{"DO $é$ BEGIN NULL; END $é$", "SELECT 1"},
		}, {
			name: "sqlite trigger bodies",
			input: `
				CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = 1; END;
				CREATE TRIGGER u
				AFTER INSERT ON x
				BEGIN
					-- copy it
					INSERT INTO y VALUES (NEW.end) ;
					DELETE FROM z;
				END;
				SELECT 1;
			`,
			bodies: []string{
				"CREATE TRIGGER t AFTER UPDATE ON users BEGIN UPDATE users SET a = 1; END",
				"CREATE TRIGGER u AFTER INSERT ON x BEGIN INSERT INTO y VALUES (NEW.end) ; DELETE FROM z; END",
				"SELECT 1",
			},
		}, {
			name:   "end after a dot or in backticks is a name",
			input:  "CREATE TRIGGER t AFTER INSERT ON x BEGIN UPDATE y SET a = NEW.end, `end` = 1; END;\nSELECT 1;",
			bodies: []string{"CREATE TRIGGER t AFTER INSERT ON x BEGIN UPDATE y SET a = NEW.end, `end` = 1; END", "SELECT 1"},
		}, {
			name: "sqlite temp trigger with case expression",
			input: `
				create temp trigger if not exists t before insert on users
				begin
					select case when new.a < 0 then raise(abort, 'negative') end;
					insert into log values (new.a);
				end;
				select 1;
			`,
			bodies: []string{
				"create temp trigger if not exists t before insert on users begin select case when new.a < 0 then raise(abort, 'negative') end; insert into log values (new.a); end",
				"select 1",
			},
		}, {
			name: "mysql procedure with definer and nested blocks",
			input: `
				CREATE DEFINER=` + "`root`@`%`" + ` PROCEDURE p(IN n INT)
				BEGIN
					DECLARE i INT DEFAULT 0;
					outer_loop: LOOP
						SET i = i + 1;
						IF i > n THEN
							LEAVE outer_loop;
						END IF;
					END LOOP outer_loop;
					CASE n
						WHEN 1 THEN SELECT 'one';
						ELSE BEGIN
							SELECT CASE WHEN i > 1 THEN 'many' ELSE 'few' END;
						END;
					END CASE;
					WHILE i > 0 DO
						SET i = i - 1;
					END WHILE;
					REPEAT
						SET i = IF(i > 0, i, 0) + 1;
					UNTIL i >= n END /* done */ REPEAT;
				END;
				SELECT 1;
			`,
			bodies: []string{
				"CREATE DEFINER=`root`@`%` PROCEDURE p(IN n INT) BEGIN DECLARE i INT DEFAULT 0; outer_loop: LOOP SET i = i + 1; IF i > n THEN LEAVE outer_loop; END IF; END LOOP outer_loop; " +
					"CASE n WHEN 1 THEN SELECT 'one'; ELSE BEGIN SELECT CASE WHEN i > 1 THEN 'many' ELSE 'few' END; END; END CASE; WHILE i > 0 DO SET i = i - 1; END WHILE; " +
					"REPEAT SET i = IF(i > 0, i, 0) + 1; UNTIL i >= n END REPEAT; END",
				"SELECT 1",
			},
		}, {
			name: "mysql definer forms",
			input: `
				CREATE DEFINER='root'@'localhost' TRIGGER a BEFORE INSERT ON t FOR EACH ROW BEGIN SET NEW.x = 1; END;
				CREATE DEFINER = root@localhost PROCEDURE b() BEGIN SELECT 1; END;
				CREATE DEFINER=app@127.0.0.1 FUNCTION c() RETURNS INT DETERMINISTIC BEGIN RETURN 1; END;
				CREATE DEFINER=CURRENT_USER EVENT d ON SCHEDULE EVERY 1 DAY DO BEGIN DELETE FROM t; DELETE FROM u; END;
				CREATE OR REPLACE DEFINER=CURRENT_USER() AGGREGATE FUNCTION e(x INT) RETURNS INT BEGIN RETURN 1; END;
				CREATE DEFINER="root"@"%" PROCEDURE f() BEGIN SELECT 1; END;
			`,
			bodies: []string{
				"CREATE DEFINER='root'@'localhost' TRIGGER a BEFORE INSERT ON t FOR EACH ROW BEGIN SET NEW.x = 1; END",
				"CREATE DEFINER = root@localhost PROCEDURE b() BEGIN SELECT 1; END",
				"CREATE DEFINER=app@127.0.0.1 FUNCTION c() RETURNS INT DETERMINISTIC BEGIN RETURN 1; END",
				"CREATE DEFINER=CURRENT_USER EVENT d ON SCHEDULE EVERY 1 DAY DO BEGIN DELETE FROM t; DELETE FROM u; END",
				"CREATE OR REPLACE DEFINER=CURRENT_USER() AGGREGATE FUNCTION e(x INT) RETURNS INT BEGIN RETURN 1; END",
				`CREATE DEFINER="root"@"%" PROCEDURE f() BEGIN SELECT 1; END`,
			},
		}, {
			name:   "definer view is not a routine",
			input:  "CREATE DEFINER=root@localhost SQL SECURITY DEFINER VIEW v AS SELECT 1 AS begin_at;\nSELECT 2;",
			bodies: []string{"CREATE DEFINER=root@localhost SQL SECURITY DEFINER VIEW v AS SELECT 1 AS begin_at", "SELECT 2"},
		}, {
			name: "mysql alter event bodies",
			input: `
				ALTER EVENT e ON SCHEDULE EVERY 1 DAY DO BEGIN UPDATE t SET a = 1; DELETE FROM u WHERE b < NOW(); END;
				ALTER DEFINER=` + "`u`@`%`" + ` EVENT f
				DO BEGIN
					IF @x THEN SELECT 1; END IF;
					UPDATE t SET a = CASE WHEN a > 1 THEN 0 ELSE a END;
				END;
				SELECT 1;
			`,
			bodies: []string{
				"ALTER EVENT e ON SCHEDULE EVERY 1 DAY DO BEGIN UPDATE t SET a = 1; DELETE FROM u WHERE b < NOW(); END",
				"ALTER DEFINER=`u`@`%` EVENT f DO BEGIN IF @x THEN SELECT 1; END IF; UPDATE t SET a = CASE WHEN a > 1 THEN 0 ELSE a END; END",
				"SELECT 1",
			},
		}, {
			name: "alter statements without bodies",
			input: `
				ALTER EVENT e DISABLE;
				ALTER FUNCTION f() RENAME TO begin;
				ALTER TRIGGER begin ON t RENAME TO t_begin;
				ALTER DEFINER = CURRENT_USER SQL SECURITY INVOKER VIEW begin AS SELECT 1;
				SELECT 1;
			`,
			bodies: []string{
				"ALTER EVENT e DISABLE",
				"ALTER FUNCTION f() RENAME TO begin",
				"ALTER TRIGGER begin ON t RENAME TO t_begin",
				"ALTER DEFINER = CURRENT_USER SQL SECURITY INVOKER VIEW begin AS SELECT 1",
				"SELECT 1",
			},
		}, {
			name: "postgres begin atomic",
			input: `
				CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END;
				CREATE OR REPLACE PROCEDURE p() LANGUAGE sql
				BEGIN ATOMIC
					INSERT INTO t VALUES (1);
				END;
			`,
			bodies: []string{
				"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1; SELECT 2; END",
				"CREATE OR REPLACE PROCEDURE p() LANGUAGE sql BEGIN ATOMIC INSERT INTO t VALUES (1); END",
			},
		}, {
			name:   "postgres return case",
			input:  "CREATE FUNCTION f(x int) RETURNS int LANGUAGE sql RETURN CASE WHEN x > 0 THEN 1 ELSE 0 END;\nSELECT 1;",
			bodies: []string{"CREATE FUNCTION f(x int) RETURNS int LANGUAGE sql RETURN CASE WHEN x > 0 THEN 1 ELSE 0 END", "SELECT 1"},
		}, {
			name: "postgres triggers without bodies",
			input: `
				CREATE TRIGGER a BEFORE UPDATE ON t FOR EACH ROW EXECUTE FUNCTION f();
				CREATE CONSTRAINT TRIGGER b AFTER INSERT ON t DEFERRABLE FOR EACH ROW EXECUTE FUNCTION f();
				CREATE EVENT TRIGGER c ON ddl_command_start EXECUTE FUNCTION f();
				SELECT 1;
			`,
			bodies: []string{
				"CREATE TRIGGER a BEFORE UPDATE ON t FOR EACH ROW EXECUTE FUNCTION f()",
				"CREATE CONSTRAINT TRIGGER b AFTER INSERT ON t DEFERRABLE FOR EACH ROW EXECUTE FUNCTION f()",
				"CREATE EVENT TRIGGER c ON ddl_command_start EXECUTE FUNCTION f()",
				"SELECT 1",
			},
		}, {
			name: "top-level transaction statements",
			input: `
				BEGIN;
				CREATE TABLE t (id int);
				COMMIT;
				begin;
				SELECT CASE WHEN true THEN 1 END;
				END;
			`,
			bodies: []string{"BEGIN", "CREATE TABLE t (id int)", "COMMIT", "begin", "SELECT CASE WHEN true THEN 1 END", "END"},
		}, {
			name: "copy from a file and to stdout",
			input: `
				COPY t FROM '/tmp/t.csv';
				COPY t TO STDOUT;
				COPY (SELECT * FROM stdin) TO STDOUT;
			`,
			bodies: []string{"COPY t FROM '/tmp/t.csv'", "COPY t TO STDOUT", "COPY (SELECT * FROM stdin) TO STDOUT"},
		}, {
			name: "postgres rule with several actions",
			input: `
				CREATE RULE r AS ON INSERT TO v DO INSTEAD (
					INSERT INTO a VALUES (NEW.x);
					INSERT INTO b VALUES (NEW.y)
				);
				CREATE RULE n AS ON UPDATE TO v DO ALSO (NOTIFY v; SELECT 1);
				SELECT 1;
			`,
			bodies: []string{
				"CREATE RULE r AS ON INSERT TO v DO INSTEAD ( INSERT INTO a VALUES (NEW.x); INSERT INTO b VALUES (NEW.y) )",
				"CREATE RULE n AS ON UPDATE TO v DO ALSO (NOTIFY v; SELECT 1)",
				"SELECT 1",
			},
		}, {
			name:   "unmatched close parenthesis is ignored",
			input:  "SELECT 1); SELECT (2);",
			bodies: []string{"SELECT 1)", "SELECT (2)"},
		}, {
			name: "begin as a parameter or column name",
			input: `
				CREATE FUNCTION overlaps(begin timestamptz, finish timestamptz) RETURNS boolean AS $$ SELECT true $$ LANGUAGE sql;
				CREATE PROCEDURE p(begin int, "end" int) LANGUAGE sql AS $$ SELECT 1 $$;
				CREATE FUNCTION spans() RETURNS TABLE (begin date, stop date) LANGUAGE sql
				BEGIN ATOMIC
					SELECT current_date, (CASE WHEN true THEN current_date END);
				END;
				SELECT 1;
			`,
			bodies: []string{
				"CREATE FUNCTION overlaps(begin timestamptz, finish timestamptz) RETURNS boolean AS $$ SELECT true $$ LANGUAGE sql",
				`CREATE PROCEDURE p(begin int, "end" int) LANGUAGE sql AS $$ SELECT 1 $$`,
				"CREATE FUNCTION spans() RETURNS TABLE (begin date, stop date) LANGUAGE sql BEGIN ATOMIC SELECT current_date, (CASE WHEN true THEN current_date END); END",
				"SELECT 1",
			},
		}, {
			name: "case inside an array subscript",
			input: `
				CREATE FUNCTION f() RETURNS int LANGUAGE sql
				BEGIN ATOMIC
					SELECT (ARRAY[1, 2])[CASE WHEN true THEN 1 END];
				END;
				SELECT 1;
			`,
			bodies: []string{
				"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT (ARRAY[1, 2])[CASE WHEN true THEN 1 END]; END",
				"SELECT 1",
			},
		}, {
			name: "mariadb for loop",
			input: `
				CREATE PROCEDURE p()
				BEGIN
					FOR i IN 1..10 DO
						INSERT INTO t VALUES (i);
					END FOR;
					lbl: FOR j IN 1..2 DO SELECT j; END FOR lbl;
					SELECT 1;
				END;
				SELECT 2;
			`,
			bodies: []string{
				"CREATE PROCEDURE p() BEGIN FOR i IN 1..10 DO INSERT INTO t VALUES (i); END FOR; lbl: FOR j IN 1..2 DO SELECT j; END FOR lbl; SELECT 1; END",
				"SELECT 2",
			},
		}, {
			name: "case before a locking clause",
			input: `
				CREATE PROCEDURE p()
				BEGIN
					SELECT id INTO v FROM t WHERE s = CASE WHEN x THEN 'a' ELSE 'b' END FOR UPDATE;
					SELECT id INTO v FROM t WHERE s = CASE WHEN x THEN 'a' END FOR SHARE;
				END;
				CREATE FUNCTION f() RETURNS int LANGUAGE sql
				BEGIN ATOMIC
					SELECT 1 FROM t WHERE s = CASE WHEN true THEN 'a' END FOR NO KEY UPDATE;
					SELECT 1 FROM t WHERE s = CASE WHEN true THEN 'a' END FOR KEY SHARE;
				END;
				SELECT 1;
			`,
			bodies: []string{
				"CREATE PROCEDURE p() BEGIN SELECT id INTO v FROM t WHERE s = CASE WHEN x THEN 'a' ELSE 'b' END FOR UPDATE; SELECT id INTO v FROM t WHERE s = CASE WHEN x THEN 'a' END FOR SHARE; END",
				"CREATE FUNCTION f() RETURNS int LANGUAGE sql BEGIN ATOMIC SELECT 1 FROM t WHERE s = CASE WHEN true THEN 'a' END FOR NO KEY UPDATE; SELECT 1 FROM t WHERE s = CASE WHEN true THEN 'a' END FOR KEY SHARE; END",
				"SELECT 1",
			},
		}, {
			name: "names after @ or inside [] are not keywords",
			input: `
				CREATE PROCEDURE p()
				BEGIN
					SET @end = NOW();
					SET @begin = NOW(), @case = 1;
				END;
				CREATE TRIGGER tr AFTER INSERT ON t
				BEGIN
					UPDATE periods SET [end] = 1, [begin] = 2, [case] = 3 WHERE id = NEW.id;
				END;
				SELECT 1;
			`,
			bodies: []string{
				"CREATE PROCEDURE p() BEGIN SET @end = NOW(); SET @begin = NOW(), @case = 1; END",
				"CREATE TRIGGER tr AFTER INSERT ON t BEGIN UPDATE periods SET [end] = 1, [begin] = 2, [case] = 3 WHERE id = NEW.id; END",
				"SELECT 1",
			},
		}, {
			name:   "non-ascii names",
			input:  "CREATE TRIGGER tr AFTER INSERT ON t BEGIN UPDATE t SET éend = 1, beginé = 2; END;\nCREATE TABLE café (naïve text, 名前 text);",
			bodies: []string{"CREATE TRIGGER tr AFTER INSERT ON t BEGIN UPDATE t SET éend = 1, beginé = 2; END", "CREATE TABLE café (naïve text, 名前 text)"},
		}, {
			name: "mariadb begin not atomic",
			input: `
				BEGIN NOT ATOMIC
					DECLARE x INT;
					IF x IS NULL THEN SET x = 1; END IF;
					BEGIN SELECT x; END;
				END;
				begin not atomic select 1; end;
				BEGIN READ ONLY, NOT DEFERRABLE;
				COMMIT;
			`,
			bodies: []string{
				"BEGIN NOT ATOMIC DECLARE x INT; IF x IS NULL THEN SET x = 1; END IF; BEGIN SELECT x; END; END",
				"begin not atomic select 1; end",
				"BEGIN READ ONLY, NOT DEFERRABLE",
				"COMMIT",
			},
		}, {
			name:   "mysql null escape at the start of a line",
			input:  "INSERT INTO t VALUES (1,\n\\N);",
			bodies: []string{"INSERT INTO t VALUES (1, \\N)"},
		}, {
			name:   "delimiter column at the start of a line",
			input:  "CREATE TABLE csv_formats (\n  id int,\ndelimiter char(1) NOT NULL\n);\nUPDATE csv_formats SET\ndelimiter = ';';\n",
			bodies: []string{"CREATE TABLE csv_formats ( id int, delimiter char(1) NOT NULL )", "UPDATE csv_formats SET delimiter = ';'"},
		}, {
			name:   "quoted delimiter is a name",
			input:  "\"DELIMITER\" $$;$$;\n`delimiter`;",
			bodies: []string{`"DELIMITER" $$;$$`, "`delimiter`"},
		}, {
			name:  "malformed directive",
			input: "-- +migrate Up\nCREATE TABLE t (id int);\n-- +migrate Down;\nSELECT 1;",
			err:   `parse: unknown direction "Down;" after "+migrate", want "Up", "Down", "StatementBegin" or "StatementEnd" on line 3`,
		}, {
			name:  "unexpected semicolon",
			input: "SELECT 1;\n; SELECT 2;",
			err:   "parse: unexpected ';' on line 2",
		}, {
			name:  "lexer error",
			input: "SELECT 1;\nSELECT 'abc;\nSELECT 2;\n",
			err:   "parse: unclosed string starting on line 2",
		}, {
			name:  "unclosed begin",
			input: "SELECT 1;\nCREATE TRIGGER t AFTER INSERT ON x\nBEGIN\n  SELECT 1;\n",
			err:   "parse: unclosed BEGIN or CASE block starting on line 3",
		}, {
			name:  "end closes the innermost block",
			input: "CREATE PROCEDURE p()\nBEGIN\n  CASE x\n  WHEN 1 THEN SELECT 1;\n  END;\nSELECT 1;\n",
			err:   "parse: unclosed BEGIN or CASE block starting on line 2",
		}, {
			name:  "unclosed nested begin",
			input: "CREATE PROCEDURE p()\nBEGIN\n  BEGIN\n    SELECT 1;\nEND;\n",
			err:   "parse: unclosed BEGIN or CASE block starting on line 2",
		}, {
			name:  "unclosed begin not atomic",
			input: "SELECT 1;\nBEGIN NOT ATOMIC\n  SELECT 2;\n",
			err:   "parse: unclosed BEGIN or CASE block starting on line 2",
		}, {
			name:  "copy from stdin",
			input: "SELECT 1;\nCOPY t (a, b) FROM STDIN WITH (FORMAT csv);\n1,2\n\\.\n",
			err:   "parse: COPY ... FROM STDIN on line 2 is not supported, its data rows are not SQL",
		}, {
			name:  "copy from stdin at the end of input",
			input: "copy t from stdin",
			err:   "parse: COPY ... FROM STDIN on line 1 is not supported, its data rows are not SQL",
		}, {
			name:  "mysql client delimiter command",
			input: "-- +migrate Up\nCREATE TABLE t (id int);\nDELIMITER $$\nCREATE PROCEDURE p()\nBEGIN\n  SELECT 1;\nEND$$\nDELIMITER ;\n",
			err:   "parse: mysql client command DELIMITER on line 3" + delimiterError,
		}, {
			name:  "mysql client delimiter command without any semicolon",
			input: "-- +migrate Up\nDELIMITER //\nCREATE PROCEDURE p() SELECT 1 //\n",
			err:   "parse: mysql client command DELIMITER on line 2" + delimiterError,
		}, {
			name:  "lower case mysql client delimiter command",
			input: "/*!50003 SET sql_mode = '' */ ;\ndelimiter ;;\n/*!50003 CREATE*/ /*!50003 TRIGGER t BEFORE INSERT ON x FOR EACH ROW SET NEW.a = 1 */;;\ndelimiter ;\n",
			err:   "parse: mysql client command DELIMITER on line 2" + delimiterError,
		}, {
			name:  "unclosed parenthesis",
			input: "SELECT 1;\nCREATE TABLE t (\n  a int;\n-- +migrate Down\nSELECT 2;\n",
			err:   "parse: unclosed parenthesis starting on line 2",
		}, {
			name:  "unclosed innermost parenthesis",
			input: "INSERT INTO t VALUES ((1, 2);\nSELECT (3);\n",
			err:   "parse: unclosed parenthesis starting on line 1",
		}, {
			name:  "unclosed parenthesis inside a routine body",
			input: "CREATE TRIGGER t AFTER INSERT ON x\nBEGIN\n  UPDATE y SET a = (1;\nEND;\n",
			err:   "parse: unclosed parenthesis starting on line 3",
		},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			stmts, err := Parse(tt.input)
			if tt.err != "" {
				if err == nil || err.Error() != tt.err {
					t.Fatalf("Parse(%q): got error %v, want %q", tt.input, err, tt.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.input, err)
			}
			if len(stmts) != len(tt.bodies) {
				t.Fatalf("Parse(%q): got %d statements, want %d", tt.input, len(stmts), len(tt.bodies))
			}
			for i, want := range tt.bodies {
				if got := stmts[i].Body(); got != want {
					t.Errorf("statement %d: got body %q, want %q", i, got, want)
				}
			}
		})
	}
}

func TestTransactionControl(t *testing.T) {
	cases := []struct {
		input        string
		word         string // "" for a statement which neither begins nor ends a transaction
		begins, ends bool
	}{
		{input: "BEGIN", word: "BEGIN", begins: true},
		{input: "begin transaction isolation level serializable", word: "BEGIN", begins: true},
		{input: "BEGIN IMMEDIATE", word: "BEGIN", begins: true},
		{input: "/* go */ BEGIN WORK", word: "BEGIN", begins: true},
		{input: "START TRANSACTION READ WRITE", word: "START TRANSACTION", begins: true},
		{input: "COMMIT", word: "COMMIT", ends: true},
		{input: "COMMIT WORK", word: "COMMIT", ends: true},
		{input: "END", word: "END", ends: true},
		{input: "END TRANSACTION", word: "END", ends: true},
		{input: "ROLLBACK", word: "ROLLBACK", ends: true},
		{input: "ROLLBACK TRANSACTION", word: "ROLLBACK", ends: true},
		{input: "ABORT", word: "ABORT", ends: true},
		{input: "COMMIT AND NO CHAIN", word: "COMMIT", ends: true},
		{input: "COMMIT WORK AND CHAIN", word: "COMMIT AND CHAIN", begins: true, ends: true},
		{input: "rollback and chain", word: "ROLLBACK AND CHAIN", begins: true, ends: true},
		{input: "END TRANSACTION AND CHAIN", word: "END AND CHAIN", begins: true, ends: true},
		{input: "ABORT AND CHAIN", word: "ABORT AND CHAIN", begins: true, ends: true},
		{input: "ROLLBACK TO SAVEPOINT s"},
		{input: "ROLLBACK WORK TO s"},
		{input: "COMMIT PREPARED 'tx'"},
		{input: "ROLLBACK PREPARED 'tx'"},
		{input: "BEGIN NOT ATOMIC SELECT 1; END"},
		{input: "START REPLICA"},
		{input: "SAVEPOINT s"},
		{input: "RELEASE SAVEPOINT s"},
		{input: `"commit"`},
		{input: "CREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT 1; END"},
		{input: "DO $$ BEGIN PERFORM 1; END $$"},
		{input: "UPDATE t SET commit = 1"},
	}
	for _, tt := range cases {
		t.Run(tt.input, func(t *testing.T) {
			stmts, err := Parse(tt.input)
			if err != nil || len(stmts) != 1 {
				t.Fatalf("Parse(%q) = %d statements, %v", tt.input, len(stmts), err)
			}
			word, begins, ends := TransactionControl(stmts[0].Tokens)
			if word != tt.word || begins != tt.begins || ends != tt.ends {
				t.Errorf("TransactionControl(%q) = %q, %t, %t, want %q, %t, %t", tt.input, word, begins, ends, tt.word, tt.begins, tt.ends)
			}
		})
	}
}
