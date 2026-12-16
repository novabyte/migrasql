// Copyright 2026 Christopher Molozian, and contributors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cli

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/novabyte/migrasql"
)

// engine is a family of databases which share a URL scheme and a lock.
type engine int

const (
	engineUnknown engine = iota
	enginePostgres
	engineMySQL
	engineSQLite
)

func (e engine) String() string {
	switch e {
	case engineUnknown:
		return "unknown"
	case enginePostgres:
		return "postgres"
	case engineMySQL:
		return "mysql"
	case engineSQLite:
		return "sqlite"
	default:
		return fmt.Sprintf("engine(%d)", int(e))
	}
}

// drivers lists the database/sql driver names which are tried for an engine,
// in order of preference.
func (e engine) drivers() []string {
	switch e {
	case enginePostgres:
		return []string{"pgx", "pgx/v5", "postgres"}
	case engineMySQL:
		return []string{"mysql"}
	case engineSQLite:
		return []string{"sqlite", "sqlite3"}
	default:
		return nil
	}
}

// database is what is needed to open and lock a database.
type database struct {
	engine engine
	driver string
	dsn    string
}

// engineOfScheme returns the engine for a URL scheme.
func engineOfScheme(scheme string) engine {
	switch strings.ToLower(scheme) {
	case "postgres", "postgresql":
		return enginePostgres
	case "mysql", "mariadb":
		return engineMySQL
	case "sqlite", "sqlite3", "file":
		return engineSQLite
	default:
		return engineUnknown
	}
}

// engineOfDriver guesses the engine from a database/sql driver name.
func engineOfDriver(driver string) engine {
	name := strings.ToLower(driver)
	switch {
	case strings.Contains(name, "pgx"), strings.Contains(name, "postgres"):
		return enginePostgres
	case strings.Contains(name, "mysql"):
		return engineMySQL
	case strings.Contains(name, "sqlite"):
		return engineSQLite
	default:
		return engineUnknown
	}
}

// resolveDatabase chooses the driver and data source name for a database URL.
// If driver is empty it is chosen from the URL scheme among the registered
// drivers, and the URL is converted into the form that driver expects. If
// driver is set the URL is passed to it unchanged. If checkRegistered is false
// the first candidate driver is used even if it is not registered.
func resolveDatabase(rawURL, driver string, registered []string, checkRegistered bool) (database, error) {
	if rawURL == "" {
		return database{}, fmt.Errorf("no database URL, set DATABASE_URL or pass -url")
	}
	scheme, _, _ := strings.Cut(rawURL, ":")
	if driver != "" {
		e := engineOfScheme(scheme)
		if e == engineUnknown {
			e = engineOfDriver(driver)
		}
		return database{engine: e, driver: driver, dsn: rawURL}, nil
	}

	e := engineOfScheme(scheme)
	if e == engineUnknown {
		return database{}, fmt.Errorf("cannot tell the database from the URL scheme %q, use a postgres://, mysql:// or sqlite: URL or pass -driver", scheme)
	}
	candidates := e.drivers()
	chosen := ""
	for _, candidate := range candidates {
		if slices.Contains(registered, candidate) {
			chosen = candidate
			break
		}
	}
	if chosen == "" {
		if checkRegistered {
			return database{}, fmt.Errorf("no %s driver is registered, the program must import one of the database/sql drivers %q", e, candidates)
		}
		chosen = candidates[0]
	}

	dsn := rawURL
	switch e {
	case engineMySQL:
		converted, err := mysqlDSN(rawURL)
		if err != nil {
			return database{}, err
		}
		dsn = converted
	case engineSQLite:
		dsn = sqliteDSN(rawURL)
	}
	return database{engine: e, driver: chosen, dsn: dsn}, nil
}

// mysqlDSN converts a mysql://user:password@host:port/database?params URL into
// the data source name format of github.com/go-sql-driver/mysql, which does
// not accept URLs.
func mysqlDSN(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("invalid MySQL URL: %w", err)
	}
	var b strings.Builder
	if u.User != nil {
		b.WriteString(u.User.Username())
		if password, ok := u.User.Password(); ok {
			b.WriteString(":" + password)
		}
		b.WriteString("@")
	}
	if u.Host != "" {
		b.WriteString("tcp(" + u.Host + ")")
	}
	b.WriteString("/" + strings.TrimPrefix(u.Path, "/"))
	if u.RawQuery != "" {
		b.WriteString("?" + u.RawQuery)
	}
	return b.String(), nil
}

// sqliteDSN converts sqlite:path, sqlite://path and sqlite:///path URLs into
// a file path. file: URIs are passed through, since SQLite drivers accept them.
func sqliteDSN(rawURL string) string {
	scheme, rest, _ := strings.Cut(rawURL, ":")
	if strings.EqualFold(scheme, "file") {
		return rawURL
	}
	if path, ok := strings.CutPrefix(rest, "//"); ok {
		return path
	}
	return rest
}

// lockFor returns the LockFunc for a -lock flag value.
func lockFor(mode string, e engine) (migrasql.LockFunc, error) {
	switch mode {
	case "auto":
		switch e {
		case enginePostgres:
			return migrasql.PostgresLock, nil
		case engineMySQL:
			return migrasql.MySQLLock, nil
		default:
			return nil, nil
		}
	case "postgres":
		return migrasql.PostgresLock, nil
	case "mysql":
		return migrasql.MySQLLock, nil
	case "none":
		return nil, nil
	default:
		return nil, fmt.Errorf("-lock is %q, want auto, postgres, mysql or none", mode)
	}
}

// redactURL hides the password in a URL so it can be shown.
func redactURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.User == nil {
		return rawURL
	}
	return u.Redacted()
}
