// Copyright 2026 Chris Molozian, and migrasql Authors.
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"strings"
	"testing"
)

func TestResolveDatabase(t *testing.T) {
	// key is a credential with characters which a URL must escape, joined
	// into the URL so that the test does not hold a URL with credentials.
	const key, escapedKey = "k/e?y#5%:@", "k%2Fe%3Fy%235%25:%40"
	cases := []struct {
		name, url, driver string
		registered        []string
		anyDriver         bool // use the first candidate even if it is not registered, as with Options.Open
		want              database
		wantErr           string
	}{
		{name: "postgres prefers pgx", url: "postgres://u@localhost/app", registered: []string{"postgres", "pgx"}, want: database{enginePostgres, "pgx", "postgres://u@localhost/app"}},
		{name: "postgresql scheme with lib/pq", url: "postgresql://localhost/app", registered: []string{"postgres"}, want: database{enginePostgres, "postgres", "postgresql://localhost/app"}},
		{name: "postgres scheme lowercased", url: "Postgres://u@localhost/app?sslmode=disable", registered: []string{"pgx"}, want: database{enginePostgres, "pgx", "postgres://u@localhost/app?sslmode=disable"}},
		{name: "postgresql scheme lowercased for an explicit driver", url: "POSTGRESQL://localhost/App", driver: "postgres", want: database{enginePostgres, "postgres", "postgresql://localhost/App"}},
		{name: "mysql url converted", url: "mysql://root@db:3306/app?parseTime=true", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "root@tcp(db:3306)/app?parseTime=true"}},
		{name: "mysql credentials decoded", url: "mysql://us%40er:" + escapedKey + "@h/app", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "us@er:" + key + "@tcp(h)/app"}},
		{name: "mysql database name with an escaped percent", url: "mysql://u@h/my%2525db", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "u@tcp(h)/my%2525db"}},
		{name: "mysql database name with a percent", url: "mysql://u@h/50%25off", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "u@tcp(h)/50%25off"}},
		{name: "mysql database name with a space", url: "mysql://u@h/my%20db", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "u@tcp(h)/my%20db"}},
		{name: "mysql database name with an escaped slash", url: "mysql://u@h/a%2Fb", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "u@tcp(h)/a%2Fb"}},
		{name: "mysql slash in a parameter", url: "mysql://u@h/app?time_zone=%27Europe/Paris%27&parseTime=true", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "u@tcp(h)/app?time_zone=%27Europe%2FParis%27&parseTime=true"}},
		{name: "mysql without a database", url: "mysql://u@h:3306", registered: []string{"mysql"}, want: database{engineMySQL, "mysql", "u@tcp(h:3306)/"}},
		{name: "sqlite path", url: "sqlite:app.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "app.db"}},
		{name: "sqlite relative path", url: "sqlite:data/app.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "data/app.db"}},
		{name: "sqlite relative path after two slashes", url: "sqlite://data/app.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "data/app.db"}},
		{name: "sqlite absolute path", url: "sqlite:///var/lib/app.db", registered: []string{"sqlite3"}, want: database{engineSQLite, "sqlite3", "/var/lib/app.db"}},
		{name: "sqlite absolute path after one slash", url: "sqlite:/var/lib/app.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "/var/lib/app.db"}},
		{name: "sqlite memory", url: "sqlite::memory:", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", ":memory:"}},
		{name: "sqlite path decoded", url: "sqlite:my%20db.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "my db.db"}},
		{name: "sqlite path with an escaped percent", url: "sqlite:100%25.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "100%.db"}},
		{name: "sqlite plus kept", url: "sqlite:a+b.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "a+b.db"}},
		{name: "sqlite3 absolute path decoded", url: "sqlite3:///var/lib/my%20app.db", registered: []string{"sqlite3"}, want: database{engineSQLite, "sqlite3", "/var/lib/my app.db"}},
		{name: "sqlite query string kept", url: "sqlite:my%20db.db?_pragma=busy_timeout%285000%29&_txlock=immediate", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "my db.db?_pragma=busy_timeout%285000%29&_txlock=immediate"}},
		{name: "sqlite file uri kept", url: "file:app.db?mode=memory", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "file:app.db?mode=memory"}},
		{name: "sqlite file uri not decoded", url: "file:my%20db.db?mode=ro", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "file:my%20db.db?mode=ro"}},
		{name: "sqlite file uri scheme lowercased", url: "FILE:App.db", registered: []string{"sqlite"}, want: database{engineSQLite, "sqlite", "file:App.db"}},
		{name: "unregistered driver allowed", url: "postgres://localhost/app", anyDriver: true, want: database{enginePostgres, "pgx", "postgres://localhost/app"}},
		{name: "explicit driver with a data source name", url: "host=localhost:5432 dbname=app", driver: "pgx", want: database{enginePostgres, "pgx", "host=localhost:5432 dbname=app"}},
		{name: "explicit driver with a mysql url", url: "mysql://root@db/app", driver: "custom", want: database{engineMySQL, "custom", "root@tcp(db)/app"}},
		{name: "unknown scheme", url: "oracle://db/app", wantErr: `unknown URL scheme "oracle", use a postgres://, mysql:// or sqlite: URL, or pass -driver`},
		{name: "driver not registered", url: "postgres://localhost/app", registered: []string{"mysql"}, wantErr: `no postgres driver is registered, the program must import a database/sql driver named "pgx", "pgx/v5" or "postgres"; see package github.com/novabyte/migrasql/cli`},
		{name: "mysql driver not registered", url: "mysql://localhost/app", registered: []string{"pgx"}, wantErr: `no mysql driver is registered, the program must import a database/sql driver named "mysql";`},
		{name: "url without a scheme", url: "localhost:5432/app", wantErr: "cannot tell the database from the URL, use a postgres://, mysql:// or sqlite: URL, or pass -driver"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveDatabase(tt.url, tt.driver, tt.registered, !tt.anyDriver)
			errText := ""
			if err != nil {
				errText = err.Error()
			}
			if got != tt.want || (err == nil) != (tt.wantErr == "") || !strings.Contains(errText, tt.wantErr) {
				t.Errorf("resolveDatabase() = %+v, %v, want %+v, %q", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// TestResolveDatabaseURLErrors checks that a URL which cannot be converted
// gets a fixed message, without any part of the URL, which can hold secrets.
func TestResolveDatabaseURLErrors(t *testing.T) {
	const (
		invalidMySQL  = "invalid MySQL URL, check its host, port and percent-escapes, and percent-encode / ? # % in the user name and password"
		invalidSQLite = "invalid SQLite URL, check the percent-escapes in its path, a literal % is written %25"
		mysqlForm     = "invalid MySQL URL, write it as mysql://user@host:port/database"
		postgresForm  = "invalid PostgreSQL URL, write it as postgres://user@host:port/database"
		// key is joined into the URLs so that the test does not hold a URL
		// with credentials.
		key = "k3y9"
	)
	cases := []struct {
		name, url, want string
		hidden          []string // parts of the URL which the error must not contain
	}{
		{name: "mysql unescaped slash read as a port", url: "mysql://root:" + key + "/tail@db:3306/app", want: invalidMySQL, hidden: []string{key, "tail"}},
		{name: "mysql bad port", url: "mysql://root:" + key + "@db:33o6/app", want: invalidMySQL, hidden: []string{key, "33o6"}},
		{name: "mysql bad escape in the credentials", url: "mysql://root:" + key + "%zz@db/app", want: invalidMySQL, hidden: []string{key, "%zz"}},
		{name: "mysql bad escape in the host", url: "mysql://root:" + key + "@d%zzb/app", want: invalidMySQL, hidden: []string{key, "%zz"}},
		{name: "mysql user name with a colon", url: "mysql://ro%3Aot:" + key + "@db/app", want: "invalid MySQL URL, the MySQL driver cannot take a user name which contains ':'", hidden: []string{key, "ro:ot"}},
		{name: "mysql driver DSN after the scheme", url: "mysql:root:" + key + "@tcp(db:3306)/app", want: mysqlForm, hidden: []string{key, "db:3306"}},
		{name: "mysql one slash", url: "mysql:/app", want: mysqlForm},
		{name: "postgres without slashes", url: "postgres:u:" + key + "@db/app?sslmode=disable", want: postgresForm, hidden: []string{key, "db/app"}},
		{name: "postgresql uppercase without slashes", url: "POSTGRESQL:u:" + key + "@db/app", want: postgresForm, hidden: []string{key}},
		{name: "sqlite bad escape", url: "sqlite:" + key + "%zz.db", want: invalidSQLite, hidden: []string{key, "%zz"}},
		{name: "sqlite3 truncated escape", url: "sqlite3:///var/" + key + "%2", want: invalidSQLite, hidden: []string{key, "%2\""}},
		{name: "sqlite escaped question mark", url: "sqlite:" + key + "%3F.db", want: "invalid SQLite URL, its path cannot contain an escaped '?', which SQLite drivers read as the start of the parameters, use a file: URL", hidden: []string{key}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveDatabase(tt.url, "", []string{"pgx", "mysql", "sqlite", "sqlite3"}, true)
			if err == nil {
				t.Fatalf("resolveDatabase() = %+v, want error %q", got, tt.want)
			}
			if err.Error() != tt.want {
				t.Errorf("resolveDatabase() error = %q, want %q", err, tt.want)
			}
			for _, part := range tt.hidden {
				if strings.Contains(err.Error(), part) {
					t.Errorf("resolveDatabase() error = %q, which contains %q from the URL", err, part)
				}
			}
		})
	}
}
