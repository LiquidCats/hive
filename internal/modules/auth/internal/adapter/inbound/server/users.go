package server

import (
	"context"
	"uuid"

	"github.com/LiquidCats/libraries/logger"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/ports"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

var _ hivev1.UserServiceServer = (*Users)(nil)

// Users serves user management.
type Users struct {
	hivev1.UnimplementedUserServiceServer

	users ports.Users
	log   logger.Logger
}

func NewUsers(users ports.Users, log logger.Logger) *Users {
	return &Users{
		UnimplementedUserServiceServer: hivev1.UnimplementedUserServiceServer{},

		users: users,
		log:   log,
	}
}

// ListUsers implements [hivev1.UserServiceServer].
func (s *Users) ListUsers(ctx context.Context, req *hivev1.ListUsersRequest) (*hivev1.ListUsersResponse, error) {
	cursor, err := paging.Parse(req.Cursor) //nolint:protogetter // absent and "" differ
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	users, cursors, err := s.users.ListUsers(ctx, cursor)
	if err != nil {
		return nil, fail(s.log, err)
	}

	resp := &hivev1.ListUsersResponse{
		Users:          make([]*hivev1.User, len(users)),
		NextCursor:     paging.Format(cursors.Next),
		PreviousCursor: paging.Format(cursors.Prev),
	}

	for i, user := range users {
		resp.Users[i] = &hivev1.User{
			Id:        user.ID.String(),
			Username:  user.Name.String(),
			Role:      user.Role.String(),
			Disabled:  user.Disabled,
			CreatedAt: timestamppb.New(user.CreatedAt),
		}
	}

	return resp, nil
}

// EnableUser implements [hivev1.UserServiceServer].
func (s *Users) EnableUser(ctx context.Context, req *hivev1.EnableUserRequest) (*hivev1.EnableUserResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	if err = s.users.EnableUser(ctx, id); err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.EnableUserResponse{}, nil
}

// DisableUser implements [hivev1.UserServiceServer].
func (s *Users) DisableUser(ctx context.Context, req *hivev1.DisableUserRequest) (*hivev1.DisableUserResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	actor, ok := identity.FromContext(ctx)
	if !ok {
		return nil, fail(s.log, domainerrors.ErrUnauthenticated)
	}

	if err = s.users.DisableUser(ctx, actor.UserID, id); err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.DisableUserResponse{}, nil
}

// SetUserRole implements [hivev1.UserServiceServer].
func (s *Users) SetUserRole(ctx context.Context, req *hivev1.SetUserRoleRequest) (*hivev1.SetUserRoleResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	var role values.Role
	if err = role.UnmarshalText([]byte(req.GetRole())); err != nil {
		return nil, fail(s.log, err)
	}

	actor, ok := identity.FromContext(ctx)
	if !ok {
		return nil, fail(s.log, domainerrors.ErrUnauthenticated)
	}

	if err = s.users.SetRole(ctx, actor.UserID, id, role); err != nil {
		return nil, fail(s.log, err)
	}

	return &hivev1.SetUserRoleResponse{}, nil
}
