package app_test

import (
	"context"
	"database/sql"
	"testing"
	"uuid"

	"github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	app "github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/auth/tests/mocks"
)

type UsersSuite struct {
	suite.Suite

	queries *mocks.MockQuerier
	tx      *mocks.MockTxManager
	users   *app.Users
	owner   values.UserID
}

func TestUsersSuite(t *testing.T) {
	suite.Run(t, new(UsersSuite))
}

func (s *UsersSuite) SetupTest() {
	s.queries = mocks.NewMockQuerier(s.T())
	s.tx = mocks.NewMockTxManager(s.T())
	s.users = app.NewUsers(s.queries, s.tx)
	s.owner = uuid.NewV7()
}

func (s *UsersSuite) TestListUsers() {
	first, second, pivot := uuid.NewV7(), uuid.NewV7(), uuid.NewV7()
	want := []entities.User{{ID: first, Name: "alice", Role: values.RoleOwner}, {ID: second, Name: "bob", Disabled: true}}
	alice := database.User{ID: first, Name: "alice", Role: "owner"}
	bob := database.User{ID: second, Name: "bob", Role: "user", DisabledAt: sql.NullTime{Valid: true}}

	s.queries.EXPECT().ListUsers(mock.Anything, database.ListUsersParams{ID: pivot, Limit: paging.Size + 1}).
		Return([]database.User{alice, bob}, nil).Once()
	got, cursors, err := s.users.ListUsers(s.T().Context(), values.Cursor{ID: pivot})
	s.Require().NoError(err)
	s.Equal(want, got)
	s.Equal(&values.Cursor{ID: first, Before: true}, cursors.Prev)

	// The query returns nearest first, the page is oldest first.
	s.queries.EXPECT().
		ListUsersBefore(mock.Anything, database.ListUsersBeforeParams{ID: pivot, Limit: paging.Size + 1}).
		Return([]database.User{bob, alice}, nil).Once()
	got, cursors, err = s.users.ListUsers(s.T().Context(), values.Cursor{ID: pivot, Before: true})
	s.Require().NoError(err)
	s.Equal(want, got)
	s.Equal(&values.Cursor{ID: second}, cursors.Next)
}

func (s *UsersSuite) TestListUsers_Errors() {
	s.queries.EXPECT().ListUsers(mock.Anything, mock.Anything).Return(nil, errBoom).Once()
	_, _, err := s.users.ListUsers(s.T().Context(), values.Cursor{})
	s.Require().ErrorIs(err, errBoom)

	s.queries.EXPECT().ListUsersBefore(mock.Anything, mock.Anything).Return(nil, errBoom).Once()
	_, _, err = s.users.ListUsers(s.T().Context(), values.Cursor{ID: uuid.NewV7(), Before: true})
	s.ErrorIs(err, errBoom)
}

func (s *UsersSuite) TestEnableUser() {
	for name, tt := range map[string]struct {
		changed int64
		err     error
		want    error
	}{
		"success":   {changed: 1},
		"not found": {want: domainerrors.ErrUserNotFound},
		"error":     {err: errBoom, want: errBoom},
	} {
		s.Run(name, func() {
			id := uuid.NewV7()
			s.queries.EXPECT().EnableUserByID(mock.Anything, id).Return(tt.changed, tt.err).Once()

			s.ErrorIs(s.users.EnableUser(s.T().Context(), id), tt.want)
		})
	}
}

func (s *UsersSuite) TestDisableUser_Self() {
	s.ErrorIs(s.users.DisableUser(s.T().Context(), s.owner, s.owner), domainerrors.ErrCannotManageSelf)
}

func (s *UsersSuite) TestDisableUser_Success() {
	id, queries := uuid.NewV7(), s.transaction()
	queries.EXPECT().DisableUserByID(mock.Anything, id).Return(1, nil).Once()
	queries.EXPECT().DeleteSessionsByUser(mock.Anything, id).Return(nil).Once()

	s.NoError(s.users.DisableUser(s.T().Context(), s.owner, id))
}

func (s *UsersSuite) TestDisableUser_NotFound() {
	id, queries := uuid.NewV7(), s.transaction()
	queries.EXPECT().DisableUserByID(mock.Anything, id).Return(0, nil).Once()

	s.ErrorIs(s.users.DisableUser(s.T().Context(), s.owner, id), domainerrors.ErrUserNotFound)
}

func (s *UsersSuite) TestDisableUser_Errors() {
	id, queries := uuid.NewV7(), s.transaction()
	queries.EXPECT().DisableUserByID(mock.Anything, id).Return(0, errBoom).Once()
	s.Require().ErrorIs(s.users.DisableUser(s.T().Context(), s.owner, id), errBoom)

	// The error must reach the transaction, or the user is disabled but still signed in.
	queries = s.transaction()
	queries.EXPECT().DisableUserByID(mock.Anything, id).Return(1, nil).Once()
	queries.EXPECT().DeleteSessionsByUser(mock.Anything, id).Return(errBoom).Once()
	s.ErrorIs(s.users.DisableUser(s.T().Context(), s.owner, id), errBoom)
}

func (s *UsersSuite) TestSetRole_Success() {
	for _, role := range []values.Role{values.RoleAdmin, values.RoleUser} {
		s.Run(role.String(), func() {
			id := uuid.NewV7()
			s.queries.EXPECT().
				SetUserRoleByID(mock.Anything, database.SetUserRoleByIDParams{Role: role.String(), ID: id}).
				Return(1, nil).Once()

			s.NoError(s.users.SetRole(s.T().Context(), s.owner, id, role))
		})
	}
}

func (s *UsersSuite) TestSetRole_Self() {
	s.ErrorIs(s.users.SetRole(s.T().Context(), s.owner, s.owner, values.RoleUser), domainerrors.ErrCannotManageSelf)
}

func (s *UsersSuite) TestSetRole_Owner() {
	s.ErrorIs(s.users.SetRole(s.T().Context(), s.owner, uuid.NewV7(), values.RoleOwner), values.ErrInvalidRole)
}

func (s *UsersSuite) TestSetRole_QueryError() {
	s.queries.EXPECT().SetUserRoleByID(mock.Anything, mock.Anything).Return(0, errBoom).Once()

	s.ErrorIs(s.users.SetRole(s.T().Context(), s.owner, uuid.NewV7(), values.RoleAdmin), errBoom)
}

// The update skips missing and disabled users alike; reading the user tells them apart.
func (s *UsersSuite) TestSetRole_NothingChanged() {
	for name, tt := range map[string]struct{ stored, want error }{
		"missing":  {stored: sql.ErrNoRows, want: domainerrors.ErrUserNotFound},
		"disabled": {want: domainerrors.ErrUserDisabled},
		"error":    {stored: errBoom, want: errBoom},
	} {
		s.Run(name, func() {
			id := uuid.NewV7()
			s.queries.EXPECT().SetUserRoleByID(mock.Anything, mock.Anything).Return(0, nil).Once()
			s.queries.EXPECT().GetUserByID(mock.Anything, id).Return(database.User{}, tt.stored).Once()

			s.ErrorIs(s.users.SetRole(s.T().Context(), s.owner, id, values.RoleAdmin), tt.want)
		})
	}
}

// transaction expects one and returns its querier. That is not s.queries, so a query outside the transaction fails.
func (s *UsersSuite) transaction() *mocks.MockQuerier {
	queries := mocks.NewMockQuerier(s.T())
	s.tx.EXPECT().Transactional(mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, fn func(context.Context, database.Querier) error, _ ...sqlite.TxOption) error {
			return fn(ctx, queries)
		}).Once()

	return queries
}
