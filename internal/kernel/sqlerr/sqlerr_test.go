package sqlerr_test

import (
	"testing"

	db "github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/rotisserie/eris"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LiquidCats/hive/internal/kernel/sqlerr"
)

func TestIsUnique(t *testing.T) {
	t.Parallel()

	conn, err := db.Connect(t.Context(), db.WithDatabase(":memory:"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	exec := func(query string) error {
		_, execErr := conn.ExecContext(t.Context(), query)

		return execErr
	}
	require.NoError(t, exec("CREATE TABLE items (name text UNIQUE CHECK (name <> ''))"))
	require.NoError(t, exec("INSERT INTO items VALUES ('a')"))

	duplicate := exec("INSERT INTO items VALUES ('a')")
	assert.True(t, sqlerr.IsUnique(duplicate))
	assert.True(t, sqlerr.IsUnique(eris.Wrap(duplicate, "insert")))

	assert.False(t, sqlerr.IsUnique(exec("INSERT INTO items VALUES ('')")), "another constraint")
	assert.False(t, sqlerr.IsUnique(eris.New("UNIQUE constraint failed")), "not from SQLite")
	assert.False(t, sqlerr.IsUnique(nil))
}
