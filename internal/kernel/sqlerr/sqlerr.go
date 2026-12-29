// Package sqlerr recognizes SQLite errors.
package sqlerr

import (
	"github.com/rotisserie/eris"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// IsUnique reports whether err is a violated UNIQUE constraint.
func IsUnique(err error) bool {
	var sqliteErr *sqlite.Error

	return eris.As(err, &sqliteErr) && sqliteErr.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE
}
