package server_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"uuid"

	db "github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/LiquidCats/libraries/logger"
	"github.com/rotisserie/eris"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/repositories"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/inbound/server"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/outbound/database"
	app "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/repositories/migrations"
	"github.com/LiquidCats/hive/internal/modules/repositories/tests/mocks"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
	"github.com/LiquidCats/hive/tests/grpctest"
)

const repoURL = "https://git.test/org/apps.git"

type hive struct {
	*grpctest.Server

	client hivev1.RepositoryServiceClient
	repos  *app.Repos
	remote *mocks.MockGitRemote
}

func newHive(t *testing.T) *hive {
	t.Helper()

	// :memory: is per connection; Connect defaults to a single one.
	conn, err := db.Connect(t.Context(), db.WithDatabase(":memory:"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.MigrateUp(t.Context(), conn, migrations.FS))

	aead, err := app.NewCipher(bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)

	remote := mocks.NewMockGitRemote(t)
	repos := app.NewRepos(database.New(conn), aead, remote)
	srv := grpctest.Serve(t, repositories.Rules(), func(r grpc.ServiceRegistrar) {
		hivev1.RegisterRepositoryServiceServer(r,
			server.NewRepositories(repos, logger.NewSlogAdapter(io.Discard)))
	})

	return &hive{Server: srv, client: hivev1.NewRepositoryServiceClient(srv.Conn), repos: repos, remote: remote}
}

func (h *hive) create(t *testing.T, in entities.RepoInput) *entities.Repo {
	t.Helper()

	h.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(nil).Once()

	stored, err := h.repos.CreateRepo(t.Context(), in)
	require.NoError(t, err)

	return stored
}

func TestRepositories_Access(t *testing.T) {
	t.Parallel()

	type call = func(ctx context.Context, h *hive, id string) error

	list := func(ctx context.Context, h *hive, _ string) error {
		_, err := h.client.ListRepositories(ctx, &hivev1.ListRepositoriesRequest{})

		return err
	}
	get := func(ctx context.Context, h *hive, id string) error {
		_, err := h.client.GetRepository(ctx, &hivev1.GetRepositoryRequest{Id: id})

		return err
	}
	create := func(in *hivev1.RepositoryInput) call {
		return func(ctx context.Context, h *hive, _ string) error {
			_, err := h.client.CreateRepository(ctx, &hivev1.CreateRepositoryRequest{Repository: in})

			return err
		}
	}
	update := func(in *hivev1.RepositoryInput) call {
		return func(ctx context.Context, h *hive, id string) error {
			_, err := h.client.UpdateRepository(ctx, &hivev1.UpdateRepositoryRequest{Id: id, Repository: in})

			return err
		}
	}
	remove := func(ctx context.Context, h *hive, id string) error {
		_, err := h.client.DeleteRepository(ctx, &hivev1.DeleteRepositoryRequest{Id: id})

		return err
	}
	other := &hivev1.RepositoryInput{Url: "https://git.test/other"}
	same := &hivev1.RepositoryInput{Url: repoURL, Username: "u"}

	tests := []struct {
		name       string
		as         values.Role
		call       call
		id         string // defaults to the stored repository
		checks     bool   // the remote is checked, and passes
		wantStatus int
		wantCode   string
	}{
		{name: "user lists", as: values.RoleUser, call: list, wantStatus: http.StatusOK},
		{name: "user gets", as: values.RoleUser, call: get, wantStatus: http.StatusOK},
		{name: "user cannot create", as: values.RoleUser, call: create(other),
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "user cannot update", as: values.RoleUser, call: update(same),
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "user cannot delete", as: values.RoleUser, call: remove,
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "admin creates", as: values.RoleAdmin, call: create(other), checks: true, wantStatus: http.StatusOK},
		{name: "admin updates", as: values.RoleAdmin, call: update(same), checks: true, wantStatus: http.StatusOK},
		{name: "admin deletes", as: values.RoleAdmin, call: remove, wantStatus: http.StatusOK},

		{name: "duplicate url", as: values.RoleAdmin, call: create(same), checks: true,
			wantStatus: http.StatusConflict, wantCode: "repo_url_taken"},
		{name: "no body", as: values.RoleAdmin, call: create(nil),
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "file url", as: values.RoleAdmin, call: create(&hivev1.RepositoryInput{Url: "file:///etc/passwd"}),
			wantStatus: http.StatusBadRequest, wantCode: "invalid_repo_url"},
		{name: "credentials in url", as: values.RoleAdmin,
			call:       create(&hivev1.RepositoryInput{Url: "https://u:token@git.test/r"}),
			wantStatus: http.StatusBadRequest, wantCode: "invalid_repo_url"},
		{name: "ssh without key", as: values.RoleAdmin, call: create(&hivev1.RepositoryInput{Url: "git@git.test:org/r.git"}),
			wantStatus: http.StatusBadRequest, wantCode: "invalid_repo_credentials"},
		{name: "long name", as: values.RoleAdmin,
			call:       create(&hivev1.RepositoryInput{Url: "https://git.test/r", Name: strings.Repeat("n", 256)}),
			wantStatus: http.StatusBadRequest, wantCode: "invalid_repo_name"},
		{name: "url change keeping password", as: values.RoleAdmin,
			call:       update(&hivev1.RepositoryInput{Url: "https://evil.test/r", Username: "u"}),
			wantStatus: http.StatusBadRequest, wantCode: "repo_credentials_required"},
		{name: "malformed id", as: values.RoleUser, call: get, id: "not-a-uuid",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "malformed update id", as: values.RoleAdmin, call: update(same), id: "not-a-uuid",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "malformed delete id", as: values.RoleAdmin, call: remove, id: "not-a-uuid",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "unknown repo", as: values.RoleUser, call: get, id: uuid.NewV7().String(),
			wantStatus: http.StatusNotFound, wantCode: "repo_not_found"},
		{name: "delete unknown repo", as: values.RoleAdmin, call: remove, id: uuid.NewV7().String(),
			wantStatus: http.StatusNotFound, wantCode: "repo_not_found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHive(t)
			id := h.create(t, entities.RepoInput{URL: repoURL, Username: "u", Password: new("secret")}).ID.String()

			if tt.id != "" {
				id = tt.id
			}

			if tt.checks {
				h.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(nil).Once()
			}

			status, code, msg := grpctest.Result(tt.call(h.AsRole(t, tt.as), h, id))

			assert.Equal(t, tt.wantStatus, status, msg)
			assert.Equal(t, tt.wantCode, code)
		})
	}
}

func TestUpdateRepository_URLTaken(t *testing.T) {
	t.Parallel()

	h := newHive(t)
	h.create(t, entities.RepoInput{URL: repoURL})
	second := h.create(t, entities.RepoInput{URL: "https://git.test/second"})
	h.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(nil).Once()

	_, err := h.client.UpdateRepository(h.AsRole(t, values.RoleAdmin), &hivev1.UpdateRepositoryRequest{
		Id: second.ID.String(), Repository: &hivev1.RepositoryInput{Url: repoURL},
	})

	status, code, _ := grpctest.Result(err)
	assert.Equal(t, http.StatusConflict, status)
	assert.Equal(t, "repo_url_taken", code)
}

func TestRepositories_CheckFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		err      error
		wantCode string
		wantMsg  string
	}{
		{err: domainerrors.ErrRepoUnreachable, wantCode: "repo_unreachable", wantMsg: "Could not connect to the repository"},
		{err: domainerrors.ErrRepoAccessDenied, wantCode: "repo_access_denied",
			wantMsg: "Repository not found or credentials rejected"},
	}

	for _, tt := range tests {
		t.Run(tt.wantCode, func(t *testing.T) {
			t.Parallel()

			h := newHive(t)
			// The git error names internal hosts; it goes to the log, not the client.
			h.remote.EXPECT().Check(mock.Anything, mock.Anything).
				Return(eris.Wrap(tt.err, "dial tcp 10.0.0.7:443: connection refused")).Once()

			_, err := h.client.CreateRepository(h.AsRole(t, values.RoleAdmin),
				&hivev1.CreateRepositoryRequest{Repository: &hivev1.RepositoryInput{Url: repoURL}})

			status, code, msg := grpctest.Result(err)
			assert.Equal(t, http.StatusBadRequest, status)
			assert.Equal(t, tt.wantCode, code)
			assert.Equal(t, tt.wantMsg, msg)
		})
	}
}

func TestRepositories_SecretsNeverReturned(t *testing.T) {
	t.Parallel()

	h := newHive(t)
	h.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(nil).Times(2)

	admin, user := h.AsRole(t, values.RoleAdmin), h.AsRole(t, values.RoleUser)
	noSecret := func(msg proto.Message) {
		body, err := protojson.Marshal(msg)
		require.NoError(t, err)
		assert.NotContains(t, string(body), "hunter2")
	}

	created, err := h.client.CreateRepository(admin, &hivev1.CreateRepositoryRequest{Repository: &hivev1.RepositoryInput{
		Name: "apps", Url: repoURL, Username: "u", Password: new("hunter2"), Insecure: true,
	}})
	require.NoError(t, err)
	noSecret(created)

	repo := created.GetRepository()
	assert.Equal(t, "apps", repo.GetName())
	assert.Equal(t, "u", repo.GetUsername())
	assert.True(t, repo.GetInsecure())
	assert.True(t, repo.GetHasPassword())
	assert.False(t, repo.GetHasSshPrivateKey())

	// Omitting the password on update keeps it.
	updated, err := h.client.UpdateRepository(admin, &hivev1.UpdateRepositoryRequest{
		Id: repo.GetId(), Repository: &hivev1.RepositoryInput{Url: repoURL, Username: "u"},
	})
	require.NoError(t, err)
	noSecret(updated)
	assert.True(t, updated.GetRepository().GetHasPassword())

	got, err := h.client.GetRepository(user, &hivev1.GetRepositoryRequest{Id: repo.GetId()})
	require.NoError(t, err)
	noSecret(got)
	assert.True(t, got.GetRepository().GetHasPassword())

	list, err := h.client.ListRepositories(user, &hivev1.ListRepositoriesRequest{})
	require.NoError(t, err)
	noSecret(list)
	require.Len(t, list.GetRepositories(), 1)
}

func TestListRepositories_Pagination(t *testing.T) {
	t.Parallel()

	h := newHive(t)
	ctx := h.AsRole(t, values.RoleUser)

	for i := range 12 {
		h.create(t, entities.RepoInput{URL: fmt.Sprintf("https://git.test/r%02d", i)})
	}

	page, err := h.client.ListRepositories(ctx, &hivev1.ListRepositoriesRequest{})
	require.NoError(t, err)
	require.Len(t, page.GetRepositories(), 10)
	assert.Equal(t, "https://git.test/r00", page.GetRepositories()[0].GetUrl())
	assert.Equal(t, "after:"+page.GetRepositories()[9].GetId(), page.GetNextCursor())
	assert.Nil(t, page.PreviousCursor)

	last, err := h.client.ListRepositories(ctx, &hivev1.ListRepositoriesRequest{Cursor: page.NextCursor})
	require.NoError(t, err)
	require.Len(t, last.GetRepositories(), 2)
	assert.Nil(t, last.NextCursor)
	assert.Equal(t, "before:"+last.GetRepositories()[0].GetId(), last.GetPreviousCursor())

	back, err := h.client.ListRepositories(ctx, &hivev1.ListRepositoriesRequest{Cursor: last.PreviousCursor})
	require.NoError(t, err)
	assert.True(t, proto.Equal(page, back))

	_, err = h.client.ListRepositories(ctx, &hivev1.ListRepositoriesRequest{Cursor: new("not-a-cursor")})
	status, code, _ := grpctest.Result(err)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "bad_request", code)
}
