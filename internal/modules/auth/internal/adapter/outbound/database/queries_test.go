package database_test

import (
	"context"
	"database/sql"
	"io/fs"
	"testing"
	"testing/fstest"
	"time"
	"uuid"

	db "github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LiquidCats/hive/internal/kernel/sqlerr"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/auth/migrations"
)

func TestCreateUser_FirstIsOwner(t *testing.T) {
	t.Parallel()

	queries, _ := newQueries(t)

	owner := createUser(t, queries, "alice")
	assert.Equal(t, "owner", owner.Role)
	assert.False(t, owner.DisabledAt.Valid)
	assert.False(t, owner.CreatedAt.IsZero())

	later := createUser(t, queries, "bob")
	assert.Equal(t, "user", later.Role)
	assert.True(t, later.DisabledAt.Valid, "waits for approval")

	got, err := queries.GetUserByID(t.Context(), owner.ID)
	require.NoError(t, err)
	assert.Equal(t, owner, got)

	got, err = queries.GetUserByName(t.Context(), "bob")
	require.NoError(t, err)
	assert.Equal(t, later, got)

	_, err = queries.CreateUser(t.Context(), database.CreateUserParams{ID: uuid.NewV7(), Name: "alice"})
	assert.True(t, sqlerr.IsUnique(err), "%v", err)
}

func TestMissingUser(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	queries, _ := newQueries(t)
	id := uuid.NewV7()

	_, err := queries.GetUserByID(ctx, id)
	require.ErrorIs(t, err, sql.ErrNoRows)

	_, err = queries.GetUserByName(ctx, "nobody")
	require.ErrorIs(t, err, sql.ErrNoRows)

	n, err := queries.EnableUserByID(ctx, id)
	require.NoError(t, err)
	assert.Zero(t, n)

	n, err = queries.DisableUserByID(ctx, id)
	require.NoError(t, err)
	assert.Zero(t, n)
}

func TestListUsers(t *testing.T) {
	t.Parallel()

	queries, _ := newQueries(t)

	var ids []uuid.UUID
	for _, name := range []string{"erin", "dave", "carol", "bob", "alice"} { // registration order is not name order
		ids = append(ids, createUser(t, queries, name).ID)
	}

	after := func(ctx context.Context, id uuid.UUID) ([]database.User, error) {
		return queries.ListUsers(ctx, database.ListUsersParams{ID: id, Limit: 2})
	}
	before := func(ctx context.Context, id uuid.UUID) ([]database.User, error) {
		return queries.ListUsersBefore(ctx, database.ListUsersBeforeParams{ID: id, Limit: 2})
	}

	tests := []struct {
		name  string
		list  func(context.Context, uuid.UUID) ([]database.User, error)
		pivot uuid.UUID
		want  []uuid.UUID
	}{
		{name: "first page", list: after, want: ids[:2]},
		{name: "middle page", list: after, pivot: ids[1], want: ids[2:4]},
		{name: "last page is short", list: after, pivot: ids[3], want: ids[4:]},
		{name: "past the end", list: after, pivot: ids[4]},
		{name: "unknown cursor still pages by id", list: after, pivot: uuid.NewV7()},
		{name: "before, nearest first", list: before, pivot: ids[3], want: []uuid.UUID{ids[2], ids[1]}},
		{name: "before, short page", list: before, pivot: ids[1], want: ids[:1]},
		{name: "nothing before the first", list: before, pivot: ids[0]},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel() // read only

			rows, err := tt.list(t.Context(), tt.pivot)
			require.NoError(t, err)

			var got []uuid.UUID
			for _, row := range rows {
				got = append(got, row.ID)
			}

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestSetUserRoleByID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		role    string
		pending bool
		want    int64
		// constraint: the database must reject it (UNIQUE single owner, CHECK on role).
		constraint string
	}{
		{name: "admin", role: "admin", want: 1},
		{name: "back to user", role: "user", want: 1},
		{name: "pending user", role: "admin", pending: true},
		{name: "second owner", role: "owner", constraint: "UNIQUE constraint failed"},
		{name: "unknown role", role: "unknown", constraint: "CHECK constraint failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx := t.Context()
			queries, _ := newQueries(t)
			createUser(t, queries, "alice")
			bob := createUser(t, queries, "bob")

			if !tt.pending {
				_, err := queries.EnableUserByID(ctx, bob.ID)
				require.NoError(t, err)
			}

			n, err := queries.SetUserRoleByID(ctx, database.SetUserRoleByIDParams{Role: tt.role, ID: bob.ID})

			got, getErr := queries.GetUserByID(ctx, bob.ID)
			require.NoError(t, getErr)

			if tt.constraint != "" {
				require.ErrorContains(t, err, tt.constraint)
				assert.Equal(t, "user", got.Role, "role must be unchanged")

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, n)
			assert.Equal(t, tt.want == 1, got.Role == tt.role)
		})
	}
}

func TestDisableUserByID_Demotes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	queries, _ := newQueries(t)
	createUser(t, queries, "alice")
	bob := createUser(t, queries, "bob")

	_, err := queries.EnableUserByID(ctx, bob.ID)
	require.NoError(t, err)
	_, err = queries.SetUserRoleByID(ctx, database.SetUserRoleByIDParams{Role: "admin", ID: bob.ID})
	require.NoError(t, err)

	n, err := queries.DisableUserByID(ctx, bob.ID)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	got, err := queries.GetUserByID(ctx, bob.ID)
	require.NoError(t, err)
	assert.True(t, got.DisabledAt.Valid)

	_, err = queries.EnableUserByID(ctx, bob.ID)
	require.NoError(t, err)

	got, err = queries.GetUserByID(ctx, bob.ID)
	require.NoError(t, err)
	assert.False(t, got.DisabledAt.Valid)
	assert.Equal(t, "user", got.Role, "a re-enabled admin comes back as a user")
}

func TestCredentials(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	queries, _ := newQueries(t)
	alice := createUser(t, queries, "alice")

	for _, id := range []string{"cred-1", "cred-2"} {
		require.NoError(t, queries.CreateCredential(ctx, database.CreateCredentialParams{
			ID: uuid.NewV7(), UserID: alice.ID, CredentialID: id, Credential: "{}",
		}))
	}

	err := queries.CreateCredential(ctx, database.CreateCredentialParams{
		ID: uuid.NewV7(), UserID: alice.ID, CredentialID: "cred-1", Credential: "{}",
	})
	require.True(t, sqlerr.IsUnique(err), "%v", err)

	require.NoError(t, queries.UpdateCredential(ctx, database.UpdateCredentialParams{
		Credential: `{"signCount":42}`, CredentialID: "cred-2",
	}))

	rows, err := queries.ListActiveCredentialsByUser(ctx, alice.ID)
	require.NoError(t, err)
	require.Len(t, rows, 2)

	for _, row := range rows {
		if row.CredentialID == "cred-1" {
			assert.Equal(t, "{}", row.Credential)
			require.NoError(t, queries.RevokeCredentialByID(ctx, row.ID))
		}
	}

	rows, err = queries.ListActiveCredentialsByUser(ctx, alice.ID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "cred-2", rows[0].CredentialID)
	assert.JSONEq(t, `{"signCount":42}`, rows[0].Credential)
}

func TestSessions(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	queries, _ := newQueries(t)
	alice, bob := createUser(t, queries, "alice"), createUser(t, queries, "bob")
	future := time.Now().Add(time.Hour).Unix()

	for hash, session := range map[string]database.CreateSessionParams{
		"one":     {UserID: alice.ID, ExpiresAt: future},
		"two":     {UserID: alice.ID, ExpiresAt: future},
		"expired": {UserID: bob.ID, ExpiresAt: time.Now().Add(-time.Hour).Unix()},
		"bob":     {UserID: bob.ID, ExpiresAt: future},
	} {
		session.TokenHash = hash
		require.NoError(t, queries.CreateSession(ctx, session))
	}

	// left returns the sessions that still exist.
	left := func() []string {
		var hashes []string

		for _, hash := range []string{"one", "two", "expired", "bob"} {
			_, err := queries.GetSessionUser(ctx, hash)
			if err == nil {
				hashes = append(hashes, hash)

				continue
			}

			require.ErrorIs(t, err, sql.ErrNoRows)
		}

		return hashes
	}

	row, err := queries.GetSessionUser(ctx, "one")
	require.NoError(t, err)
	assert.Equal(t, database.GetSessionUserRow{User: alice, ExpiresAt: future}, row)

	require.NoError(t, queries.DeleteExpiredSessions(ctx))
	assert.Equal(t, []string{"one", "two", "bob"}, left())

	for range 2 { // deleting a missing session is not an error
		require.NoError(t, queries.DeleteSession(ctx, "one"))
		assert.Equal(t, []string{"two", "bob"}, left())
	}

	require.NoError(t, queries.DeleteSessionsByUser(ctx, alice.ID))
	assert.Equal(t, []string{"bob"}, left())
}

func TestCeremonies(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	queries, conn := newQueries(t)

	for _, challenge := range []string{"fresh", "stale"} {
		require.NoError(t, queries.CreateCeremony(ctx, database.CreateCeremonyParams{
			ID: uuid.NewV7(), Challenge: challenge, Type: "registration", Username: "alice", Session: "{}",
		}))
	}

	_, err := conn.ExecContext(ctx,
		"UPDATE ceremonies SET created_at = datetime('now', '-11 minutes') WHERE challenge = 'stale'")
	require.NoError(t, err)
	require.NoError(t, queries.DeleteStaleCeremonies(ctx))

	_, err = queries.TakeCeremonyByChallenge(ctx, "stale")
	require.ErrorIs(t, err, sql.ErrNoRows)

	got, err := queries.TakeCeremonyByChallenge(ctx, "fresh")
	require.NoError(t, err)
	assert.Equal(t, "registration", got.Type)
	assert.Equal(t, "alice", got.Username)
	assert.Equal(t, "{}", got.Session)

	_, err = queries.TakeCeremonyByChallenge(ctx, "fresh")
	assert.ErrorIs(t, err, sql.ErrNoRows, "a challenge is single use")
}

func TestMigrationRoles_BackfillsOwner(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	conn := connect(t)

	// An install from before roles: only the first migration ran.
	v1 := fstest.MapFS{}
	for _, name := range []string{"000001_init.up.sql", "000001_init.down.sql"} {
		data, readErr := fs.ReadFile(migrations.FS, name)
		require.NoError(t, readErr)
		v1[name] = &fstest.MapFile{Data: data}
	}
	require.NoError(t, db.MigrateUp(ctx, conn, v1))

	// The oldest user is disabled, so the oldest active one becomes the owner.
	_, err := conn.ExecContext(ctx, `INSERT INTO users (id, name, created_at, disabled_at) VALUES
		(?, 'zed', '2026-01-01 00:00:00', '2026-01-05 00:00:00'),
		(?, 'alice', '2026-01-02 00:00:00', NULL),
		(?, 'bob', '2026-01-03 00:00:00', NULL)`,
		uuid.NewV7(), uuid.NewV7(), uuid.NewV7())
	require.NoError(t, err)

	require.NoError(t, db.MigrateUp(ctx, conn, migrations.FS))

	users, err := database.New(conn).ListUsers(ctx, database.ListUsersParams{Limit: 10})
	require.NoError(t, err)

	roles := map[string]string{}
	for _, user := range users {
		roles[user.Name] = user.Role
	}

	assert.Equal(t, map[string]string{"zed": "user", "alice": "owner", "bob": "user"}, roles)
}

func createUser(t *testing.T, queries *database.Queries, name string) database.User {
	t.Helper()

	user, err := queries.CreateUser(t.Context(), database.CreateUserParams{ID: uuid.NewV7(), Name: name})
	require.NoError(t, err)

	return user
}

func newQueries(t *testing.T) (*database.Queries, *sql.DB) {
	t.Helper()

	conn := connect(t)
	require.NoError(t, db.MigrateUp(t.Context(), conn, migrations.FS))

	return database.New(conn), conn
}

func connect(t *testing.T) *sql.DB {
	t.Helper()

	// :memory: is per connection; Connect defaults to a single one.
	conn, err := db.Connect(t.Context(), db.WithDatabase(":memory:"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}
