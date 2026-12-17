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
	"errors"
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
// A postgres, mysql or sqlite URL is converted into the form the drivers for
// its engine expect, and if driver is empty the driver is chosen among the
// registered ones for the engine. A URL with another scheme, or none, needs
// driver and is passed to it unchanged. If checkRegistered is false the first
// candidate driver is used even if it is not registered.
//
// Errors never quote the URL, since it can hold secrets even when it cannot
// be parsed.
func resolveDatabase(rawURL, driver string, registered []string, checkRegistered bool) (database, error) {
	if rawURL == "" {
		return database{}, fmt.Errorf("no database URL, set %s or pass -url", defaultURLEnv)
	}
	scheme := urlScheme(rawURL)
	e := engineOfScheme(scheme)
	if e == engineUnknown {
		switch {
		case driver != "":
			return database{engine: engineOfDriver(driver), driver: driver, dsn: rawURL}, nil
		case scheme != "" && strings.HasPrefix(rawURL, scheme+"://"):
			return database{}, fmt.Errorf("cannot tell the database from the URL scheme %q, use a postgres://, mysql:// or sqlite: URL or pass -driver", scheme)
		default:
			return database{}, errors.New("cannot tell the database from the URL, use a postgres://, mysql:// or sqlite: URL or pass -driver")
		}
	}

	if driver == "" {
		candidates := e.drivers()
		for _, candidate := range candidates {
			if slices.Contains(registered, candidate) {
				driver = candidate
				break
			}
		}
		if driver == "" {
			if checkRegistered {
				return database{}, fmt.Errorf("no %s driver is registered, the program must import one of the database/sql drivers %q", e, candidates)
			}
			driver = candidates[0]
		}
	}

	dsn := rawURL
	switch e {
	case enginePostgres:
		converted, err := postgresDSN(rawURL, scheme)
		if err != nil {
			return database{}, err
		}
		dsn = converted
	case engineMySQL:
		converted, err := mysqlDSN(rawURL)
		if err != nil {
			return database{}, err
		}
		dsn = converted
	case engineSQLite:
		converted, err := sqliteDSN(rawURL)
		if err != nil {
			return database{}, err
		}
		dsn = converted
	}
	return database{engine: e, driver: driver, dsn: dsn}, nil
}

// urlScheme returns the scheme which starts rawURL, or "" if it does not
// start with one, as in "host=localhost dbname=app".
func urlScheme(rawURL string) string {
	scheme, _, found := strings.Cut(rawURL, ":")
	if !found {
		return ""
	}
	for i, c := range scheme {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case i > 0 && ('0' <= c && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return ""
		}
	}
	return scheme
}

// postgresDSN writes the scheme of a postgres:// or postgresql:// URL in
// lowercase. PostgreSQL drivers only recognise a URL by its lowercase prefix
// and read anything else as keyword=value settings, which would send the
// credentials to the server as the name of a setting, so a URL without "//"
// is an error too.
func postgresDSN(rawURL, scheme string) (string, error) {
	rest := rawURL[len(scheme):]
	if !strings.HasPrefix(rest, "://") {
		return "", errors.New("invalid PostgreSQL URL, write it as postgres://user@host:port/database")
	}
	return strings.ToLower(scheme) + rest, nil
}

// mysqlDSN converts a mysql://user:password@host:port/database?params URL into
// the data source name format of github.com/go-sql-driver/mysql, which does
// not accept URLs.
func mysqlDSN(rawURL string) (string, error) {
	if _, rest, _ := strings.Cut(rawURL, ":"); !strings.HasPrefix(rest, "//") {
		// Without "//" the host and credentials would be ignored, which
		// would connect to localhost instead.
		return "", errors.New("invalid MySQL URL, write it as mysql://user@host:port/database")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		// The parser's message can quote part of the URL, such as a port
		// which is really the credentials cut off at an unescaped '/'.
		return "", errors.New("invalid MySQL URL, check its host, port and percent-escapes, and percent-encode special characters such as / ? # % in the credentials")
	}
	var b strings.Builder
	if u.User != nil {
		// The driver uses the credentials without decoding them and splits
		// them at the first ':', so they are written decoded and the user
		// name cannot hold a ':'.
		user := u.User.Username()
		if strings.Contains(user, ":") {
			return "", errors.New("invalid MySQL URL, the MySQL driver cannot take a user name which contains ':'")
		}
		b.WriteString(user)
		if password, ok := u.User.Password(); ok {
			b.WriteString(":" + password)
		}
		b.WriteString("@")
	}
	if u.Host != "" {
		b.WriteString("tcp(" + u.Host + ")")
	}
	// The driver finds the database name after the last '/' and decodes it
	// with url.PathUnescape, so it is written escaped, as is any '/' in the
	// parameters. The driver decodes the values of the parameters which can
	// hold a '/', such as loc and system variables.
	b.WriteString("/" + url.PathEscape(strings.TrimPrefix(u.Path, "/")))
	if u.RawQuery != "" {
		b.WriteString("?" + strings.ReplaceAll(u.RawQuery, "/", "%2F"))
	}
	return b.String(), nil
}

// sqliteDSN converts sqlite:path, sqlite://path and sqlite:///path URLs into
// a file path, decoding percent-escapes in the path. A query string is kept
// as it is, since the drivers read it themselves. file: URIs are passed
// through with the scheme in lowercase, since SQLite drivers accept them.
func sqliteDSN(rawURL string) (string, error) {
	scheme, rest, _ := strings.Cut(rawURL, ":")
	if strings.EqualFold(scheme, "file") {
		return "file:" + rest, nil
	}
	if path, ok := strings.CutPrefix(rest, "//"); ok {
		rest = path
	}
	escaped, query, hasQuery := strings.Cut(rest, "?")
	path, err := url.PathUnescape(escaped)
	if err != nil {
		return "", errors.New("invalid SQLite URL, check the percent-escapes in its path, a literal % is written %25")
	}
	if strings.Contains(path, "?") {
		return "", errors.New("invalid SQLite URL, its path cannot contain an escaped '?', which SQLite drivers read as the start of the parameters, use a file: URL")
	}
	if hasQuery {
		path += "?" + query
	}
	return path, nil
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
