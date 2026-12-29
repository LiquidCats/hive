package database_test

import (
	"context"
	"database/sql"
	"testing"
	"uuid"

	db "github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LiquidCats/hive/internal/kernel/sqlerr"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/repositories/migrations"
)

func TestRepo_CRUD(t *testing.T) {
	t.Parallel()

	ctx, queries := t.Context(), newQueries(t)
	id := uuid.NewV7()

	created, err := queries.CreateRepo(ctx, database.CreateRepoParams{
		ID: id, Name: "apps", Url: "git@h:apps", SshPrivateKey: "sealed key", Insecure: true,
	})
	require.NoError(t, err)
	assert.False(t, created.CreatedAt.IsZero())

	want := database.Repository{
		ID: id, Name: "apps", Url: "git@h:apps", SshPrivateKey: "sealed key", Insecure: true,
		CreatedAt: created.CreatedAt, UpdatedAt: created.UpdatedAt,
	}
	assert.Equal(t, want, created)

	got, err := queries.GetRepoByID(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	updated, err := queries.UpdateRepo(ctx, database.UpdateRepoParams{
		ID: id, Name: "new", Url: "https://h/apps", Username: "u", Password: "sealed password",
	})
	require.NoError(t, err)
	assert.Equal(t, database.Repository{
		ID: id, Name: "new", Url: "https://h/apps", Username: "u", Password: "sealed password",
		CreatedAt: created.CreatedAt, UpdatedAt: updated.UpdatedAt,
	}, updated)

	n, err := queries.DeleteRepoByID(ctx, id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)

	n, err = queries.DeleteRepoByID(ctx, id)
	require.NoError(t, err)
	assert.Zero(t, n)

	_, err = queries.GetRepoByID(ctx, id)
	require.ErrorIs(t, err, sql.ErrNoRows)

	_, err = queries.UpdateRepo(ctx, database.UpdateRepoParams{ID: id, Url: "https://h/apps"})
	require.ErrorIs(t, err, sql.ErrNoRows)
}

func TestRepo_UniqueURL(t *testing.T) {
	t.Parallel()

	ctx, queries := t.Context(), newQueries(t)
	ids := createRepos(t, queries, "https://h/a", "https://h/b")

	_, err := queries.CreateRepo(ctx, database.CreateRepoParams{ID: uuid.NewV7(), Url: "https://h/a"})
	assert.True(t, sqlerr.IsUnique(err), "%v", err)

	_, err = queries.UpdateRepo(ctx, database.UpdateRepoParams{ID: ids[1], Url: "https://h/a"})
	assert.True(t, sqlerr.IsUnique(err), "%v", err)
}

func TestListRepos(t *testing.T) {
	t.Parallel()

	queries := newQueries(t)
	ids := createRepos(t, queries, "https://h/e", "https://h/d", "https://h/c") // creation order is not URL order

	after := func(ctx context.Context, id uuid.UUID) ([]database.Repository, error) {
		return queries.ListRepos(ctx, database.ListReposParams{ID: id, Limit: 2})
	}
	before := func(ctx context.Context, id uuid.UUID) ([]database.Repository, error) {
		return queries.ListReposBefore(ctx, database.ListReposBeforeParams{ID: id, Limit: 2})
	}

	tests := []struct {
		name  string
		list  func(context.Context, uuid.UUID) ([]database.Repository, error)
		pivot uuid.UUID
		want  []uuid.UUID
	}{
		{name: "first page", list: after, want: ids[:2]},
		{name: "last page is short", list: after, pivot: ids[1], want: ids[2:]},
		{name: "past the end", list: after, pivot: ids[2]},
		{name: "before, nearest first", list: before, pivot: ids[2], want: []uuid.UUID{ids[1], ids[0]}},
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

func createRepos(t *testing.T, queries *database.Queries, urls ...string) []uuid.UUID {
	t.Helper()

	ids := make([]uuid.UUID, len(urls))
	for i, url := range urls {
		ids[i] = uuid.NewV7()
		_, err := queries.CreateRepo(t.Context(), database.CreateRepoParams{ID: ids[i], Url: url})
		require.NoError(t, err)
	}

	return ids
}

func newQueries(t *testing.T) *database.Queries {
	t.Helper()

	// :memory: is per connection; Connect defaults to a single one.
	conn, err := db.Connect(t.Context(), db.WithDatabase(":memory:"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.MigrateUp(t.Context(), conn, migrations.FS))

	return database.New(conn)
}
