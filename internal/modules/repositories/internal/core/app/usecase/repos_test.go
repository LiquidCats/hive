package app_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"testing"
	"uuid"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/outbound/database"
	app "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/repositories/tests/mocks"
)

// Values an earlier build sealed for repoID with the key of this suite. They must open forever:
// a change here means that stored credentials are lost.
const (
	sealedPassword = "lez6/QOFgpD77z/YPKUHcNllL67TQbsGpemYMdxNwZw5YJA="     // hunter2
	sealedKey      = "p4+ln9RnMqQrReMd+U1WkQgAs6kT8oxAoxYLtOEb8Vi03/6jn/u9" // private key
)

var (
	errBoom = errors.New("boom")
	repoID  = uuid.MustParse("0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b")
)

type ReposSuite struct {
	suite.Suite

	queries *mocks.MockQuerier
	remote  *mocks.MockGitRemote
	repos   *app.Repos
}

func TestReposSuite(t *testing.T) {
	suite.Run(t, new(ReposSuite))
}

func (s *ReposSuite) SetupTest() {
	aead, err := app.NewCipher(bytes.Repeat([]byte{7}, 32))
	s.Require().NoError(err)

	s.queries = mocks.NewMockQuerier(s.T())
	s.remote = mocks.NewMockGitRemote(s.T())
	s.repos = app.NewRepos(s.queries, aead, s.remote)
}

func (s *ReposSuite) TestNewCipher_KeySize() {
	for _, size := range []int{0, 16, 31, 33} {
		_, err := app.NewCipher(make([]byte, size))

		s.Error(err, size)
	}
}

func (s *ReposSuite) TestListRepos() {
	first, second, pivot := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()

	s.queries.EXPECT().ListRepos(mock.Anything, database.ListReposParams{ID: pivot, Limit: paging.Size + 1}).
		Return([]database.Repository{{ID: first}, {ID: second}}, nil).Once()
	got, cursors, err := s.repos.ListRepos(s.T().Context(), values.Cursor{ID: pivot})
	s.Require().NoError(err)
	s.Equal([]entities.Repo{{ID: first}, {ID: second}}, got)
	s.Equal(&values.Cursor{ID: first, Before: true}, cursors.Prev)

	// The query returns nearest first, the page is oldest first.
	s.queries.EXPECT().
		ListReposBefore(mock.Anything, database.ListReposBeforeParams{ID: pivot, Limit: paging.Size + 1}).
		Return([]database.Repository{{ID: second}, {ID: first}}, nil).Once()
	got, cursors, err = s.repos.ListRepos(s.T().Context(), values.Cursor{ID: pivot, Before: true})
	s.Require().NoError(err)
	s.Equal([]entities.Repo{{ID: first}, {ID: second}}, got)
	s.Equal(&values.Cursor{ID: second}, cursors.Next)
}

func (s *ReposSuite) TestListRepos_Errors() {
	s.queries.EXPECT().ListRepos(mock.Anything, mock.Anything).Return(nil, errBoom).Once()
	_, _, err := s.repos.ListRepos(s.T().Context(), values.Cursor{})
	s.Require().ErrorIs(err, errBoom)

	s.queries.EXPECT().ListReposBefore(mock.Anything, mock.Anything).Return(nil, errBoom).Once()
	_, _, err = s.repos.ListRepos(s.T().Context(), values.Cursor{ID: repoID, Before: true})
	s.Require().ErrorIs(err, errBoom)

	s.queries.EXPECT().ListRepos(mock.Anything, mock.Anything).
		Return([]database.Repository{{ID: uuid.NewV7(), Password: sealedPassword}}, nil).Once()
	_, _, err = s.repos.ListRepos(s.T().Context(), values.Cursor{})
	s.Error(err, "a secret that does not open fails the list")
}

func (s *ReposSuite) TestGetRepo_OpensStoredSecrets() {
	s.queries.EXPECT().GetRepoByID(mock.Anything, repoID).Return(database.Repository{
		ID: repoID, Name: "apps", Url: "https://h/r", Username: "u", Insecure: true,
		Password: sealedPassword, SshPrivateKey: sealedKey,
	}, nil).Once()

	got, err := s.repos.GetRepo(s.T().Context(), repoID)

	s.Require().NoError(err)
	s.Equal(&entities.Repo{
		ID: repoID, Name: "apps", URL: "https://h/r", Username: "u", Insecure: true,
		Password: "hunter2", SSHPrivateKey: "private key",
	}, got)
}

func (s *ReposSuite) TestGetRepo_SecretIsBoundToItsPlace() {
	for name, row := range map[string]database.Repository{
		"another row":    {ID: uuid.NewV7(), Password: sealedPassword},
		"another column": {ID: repoID, SshPrivateKey: sealedPassword},
		"not base64":     {ID: repoID, Password: "hunter2!"},
	} {
		s.Run(name, func() {
			s.queries.EXPECT().GetRepoByID(mock.Anything, row.ID).Return(row, nil).Once()

			_, err := s.repos.GetRepo(s.T().Context(), row.ID)

			s.Error(err)
		})
	}
}

func (s *ReposSuite) TestGetRepo_Errors() {
	for stored, want := range map[error]error{sql.ErrNoRows: domainerrors.ErrRepoNotFound, errBoom: errBoom} {
		s.Run(stored.Error(), func() {
			s.queries.EXPECT().GetRepoByID(mock.Anything, repoID).Return(database.Repository{}, stored).Once()

			_, err := s.repos.GetRepo(s.T().Context(), repoID)

			s.ErrorIs(err, want)
		})
	}
}

func (s *ReposSuite) TestCreateRepo_StoresWhatWasChecked() {
	for name, in := range map[string]entities.RepoInput{
		"password": {Name: "apps", URL: "https://h/r", Username: "u", Password: ptr("hunter2"), Insecure: true},
		"ssh key":  {URL: "git@h:r", SSHPrivateKey: ptr("private key")},
		"public":   {URL: "https://h/r"},
	} {
		s.Run(name, func() {
			var checked entities.Repo

			s.remote.EXPECT().Check(mock.Anything, mock.Anything).
				Run(func(_ context.Context, repo entities.Repo) { checked = repo }).Return(nil).Once()
			s.queries.EXPECT().CreateRepo(mock.Anything, mock.Anything).
				RunAndReturn(func(_ context.Context, arg database.CreateRepoParams) (database.Repository, error) {
					s.NotContains(arg.Password, "hunter2")
					s.NotContains(arg.SshPrivateKey, "private key")
					s.Equal(checked.Password == "", arg.Password == "", "unset secrets stay empty")
					s.Equal(checked.SSHPrivateKey == "", arg.SshPrivateKey == "")

					return database.Repository{
						ID: arg.ID, Name: arg.Name, Url: arg.Url, Username: arg.Username,
						Password: arg.Password, SshPrivateKey: arg.SshPrivateKey, Insecure: arg.Insecure,
					}, nil
				}).Once()

			got, err := s.repos.CreateRepo(s.T().Context(), in)

			s.Require().NoError(err)
			s.NotEqual(uuid.UUID{}, got.ID)
			s.Equal(in.URL, got.URL)
			s.Equal(checked, *got)
		})
	}
}

func (s *ReposSuite) TestCreateRepo_InvalidSkipsRemoteAndStore() {
	for name, in := range map[string]entities.RepoInput{
		"file url":         {URL: "file:///etc/passwd"},
		"ssh without key":  {URL: "git@h:r"},
		"https with a key": {URL: "https://h/r", SSHPrivateKey: ptr("key")},
	} {
		s.Run(name, func() {
			_, err := s.repos.CreateRepo(s.T().Context(), in)

			s.Error(err)
		})
	}
}

func (s *ReposSuite) TestCreateRepo_CheckFailsSkipsStore() {
	for _, want := range []error{domainerrors.ErrRepoUnreachable, domainerrors.ErrRepoAccessDenied} {
		s.Run(want.Error(), func() {
			s.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(want).Once()

			_, err := s.repos.CreateRepo(s.T().Context(), entities.RepoInput{URL: "https://h/r"})

			s.ErrorIs(err, want)
		})
	}
}

// The server tests cover a taken URL: only a real database makes that error.
func (s *ReposSuite) TestCreateRepo_StoreError() {
	s.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(nil).Once()
	s.queries.EXPECT().CreateRepo(mock.Anything, mock.Anything).Return(database.Repository{}, errBoom).Once()

	_, err := s.repos.CreateRepo(s.T().Context(), entities.RepoInput{URL: "https://h/r"})

	s.Require().ErrorIs(err, errBoom)
	s.NotErrorIs(err, domainerrors.ErrRepoURLTaken)
}

func (s *ReposSuite) TestUpdateRepo_KeepsSecrets() {
	s.stored(database.Repository{ID: repoID, Url: "https://h/r", Username: "u", Password: sealedPassword})

	want := entities.Repo{ID: repoID, Name: "renamed", URL: "https://h/r", Username: "u", Password: "hunter2"}
	s.remote.EXPECT().Check(mock.Anything, want).Return(nil).Once()
	s.queries.EXPECT().UpdateRepo(mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, arg database.UpdateRepoParams) (database.Repository, error) {
			s.NotContains(arg.Password, "hunter2")

			return database.Repository{
				ID: arg.ID, Name: arg.Name, Url: arg.Url, Username: arg.Username,
				Password: arg.Password, SshPrivateKey: arg.SshPrivateKey, Insecure: arg.Insecure,
			}, nil
		}).Once()

	got, err := s.repos.UpdateRepo(s.T().Context(), repoID,
		entities.RepoInput{Name: "renamed", URL: "https://h/r", Username: "u"})

	s.Require().NoError(err)
	s.Equal(want, *got)
}

func (s *ReposSuite) TestUpdateRepo_URLChangeNeedsCredentials() {
	s.stored(database.Repository{ID: repoID, Url: "https://h/r", Username: "u", Password: sealedPassword})

	_, err := s.repos.UpdateRepo(s.T().Context(), repoID, entities.RepoInput{URL: "https://evil/r", Username: "u"})

	s.ErrorIs(err, domainerrors.ErrRepoCredentialsRequired)
}

func (s *ReposSuite) TestUpdateRepo_CheckFailsSkipsStore() {
	s.stored(database.Repository{ID: repoID, Url: "https://h/r"})
	s.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(domainerrors.ErrRepoUnreachable).Once()

	_, err := s.repos.UpdateRepo(s.T().Context(), repoID, entities.RepoInput{URL: "https://h/r"})

	s.ErrorIs(err, domainerrors.ErrRepoUnreachable)
}

func (s *ReposSuite) TestUpdateRepo_StoreErrors() {
	// No rows: someone deleted the repository during the check.
	for stored, want := range map[error]error{sql.ErrNoRows: domainerrors.ErrRepoNotFound, errBoom: errBoom} {
		s.Run(stored.Error(), func() {
			s.stored(database.Repository{ID: repoID, Url: "https://h/r"})
			s.remote.EXPECT().Check(mock.Anything, mock.Anything).Return(nil).Once()
			s.queries.EXPECT().UpdateRepo(mock.Anything, mock.Anything).Return(database.Repository{}, stored).Once()

			_, err := s.repos.UpdateRepo(s.T().Context(), repoID, entities.RepoInput{URL: "https://h/r2"})

			s.ErrorIs(err, want)
		})
	}
}

func (s *ReposSuite) TestUpdateRepo_NotFound() {
	s.queries.EXPECT().GetRepoByID(mock.Anything, repoID).Return(database.Repository{}, sql.ErrNoRows).Once()

	_, err := s.repos.UpdateRepo(s.T().Context(), repoID, entities.RepoInput{URL: "https://h/r"})

	s.ErrorIs(err, domainerrors.ErrRepoNotFound)
}

func (s *ReposSuite) TestDeleteRepo() {
	for name, tt := range map[string]struct {
		deleted int64
		err     error
		want    error
	}{
		"success":   {deleted: 1},
		"not found": {want: domainerrors.ErrRepoNotFound},
		"error":     {err: errBoom, want: errBoom},
	} {
		s.Run(name, func() {
			s.queries.EXPECT().DeleteRepoByID(mock.Anything, repoID).Return(tt.deleted, tt.err).Once()

			s.ErrorIs(s.repos.DeleteRepo(s.T().Context(), repoID), tt.want)
		})
	}
}

func (s *ReposSuite) stored(row database.Repository) {
	s.queries.EXPECT().GetRepoByID(mock.Anything, row.ID).Return(row, nil).Once()
}

func ptr(v string) *string { return &v }
