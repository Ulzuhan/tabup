// Package operator is what an operator runs by hand on the machine that holds
// the database, as subcommands of the tabup binary:
//
//	tabup backup-db [destination-directory]
//	tabup reset-password --list | <email> [new-password]
//
// They replace scripts/backup-db.mjs and scripts/reset-password.mjs, which
// needed Node and better-sqlite3 and so could not run inside the image, where
// there has been no node since 0.8.0. Same arguments, same environment, same
// messages and the same refusals.
package operator

import (
	"database/sql"
	"net/url"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// fileURI is path as an SQLite URI. The driver cuts a plain name at the first
// "?", so anything that is not under our control (a destination directory)
// goes through a URI, where "?", "#" and "%" are escaped.
func fileURI(path string) string {
	return "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
}

// openReadOnly opens path without the right to change it: the live database
// is only ever read here, and a snapshot only ever checked.
func openReadOnly(path string) (*sql.DB, error) {
	sqlDB, err := sql.Open("sqlite", fileURI(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxOpenConns(1)
	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, err
	}
	return sqlDB, nil
}

func plural(n int64, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
