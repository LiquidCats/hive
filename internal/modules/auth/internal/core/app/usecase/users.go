package app

import (
	"context"
	"database/sql"
	"slices"

	"github.com/rotisserie/eris"

	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/ports"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/auth/internal/core/domain/errors"
)

var _ ports.Users = (*Users)(nil)

type Users struct {
	queries database.Querier
	tx      ports.TxManager
}

func NewUsers(queries database.Querier, tx ports.TxManager) *Users {
	return &Users{queries: queries, tx: tx}
}

// ListUsers implements [ports.Users].
func (u *Users) ListUsers(
	ctx context.Context,
	cursor values.Cursor,
) ([]entities.User, values.Cursors, error) {
	users, cursors, err := paging.Load(
		ctx, cursor,
		func(user entities.User) values.UserID { return user.ID },
		u.listAfter, u.listBefore,
	)

	return users, cursors, eris.Wrap(err, "list users")
}

// EnableUser implements [ports.Users].
func (u *Users) EnableUser(ctx context.Context, id values.UserID) error {
	n, err := u.queries.EnableUserByID(ctx, id)
	if err != nil {
		return eris.Wrap(err, "enable user")
	}

	if n == 0 {
		return domainerrors.ErrUserNotFound
	}

	return nil
}

// DisableUser implements [ports.Users].
func (u *Users) DisableUser(ctx context.Context, actor, id values.UserID) error {
	// Otherwise the owner could lock everyone out.
	if actor == id {
		return domainerrors.ErrCannotManageSelf
	}

	err := u.tx.Transactional(ctx, func(ctx context.Context, queries database.Querier) error {
		n, err := queries.DisableUserByID(ctx, id)
		if err != nil {
			return eris.Wrap(err, "disable user by id")
		}

		if n == 0 {
			return domainerrors.ErrUserNotFound
		}

		return eris.Wrap(queries.DeleteSessionsByUser(ctx, id), "delete sessions by user")
	})

	return eris.Wrap(err, "disable user")
}

// SetRole implements [ports.Users].
func (u *Users) SetRole(ctx context.Context, actor, id values.UserID, role values.Role) error {
	// Demoting themselves would leave nobody to manage users.
	if actor == id {
		return domainerrors.ErrCannotManageSelf
	}

	// There is exactly one owner, the first user.
	if role == values.RoleOwner {
		return values.ErrInvalidRole
	}

	n, err := u.queries.SetUserRoleByID(ctx, database.SetUserRoleByIDParams{Role: role.String(), ID: id})
	if err != nil {
		return eris.Wrap(err, "set user role")
	}

	if n > 0 {
		return nil
	}

	// The update itself was atomic; this only picks the error.
	_, err = u.queries.GetUserByID(ctx, id)
	if eris.Is(err, sql.ErrNoRows) {
		return domainerrors.ErrUserNotFound
	}

	if err != nil {
		return eris.Wrap(err, "get user by id")
	}

	return domainerrors.ErrUserDisabled
}

func (u *Users) listAfter(ctx context.Context, id values.UserID, limit int) ([]entities.User, error) {
	rows, err := u.queries.ListUsers(ctx, database.ListUsersParams{ID: id, Limit: int64(limit)})
	if err != nil {
		return nil, eris.Wrap(err, "after")
	}

	return toUsers(rows), nil
}

func (u *Users) listBefore(ctx context.Context, id values.UserID, limit int) ([]entities.User, error) {
	rows, err := u.queries.ListUsersBefore(ctx, database.ListUsersBeforeParams{ID: id, Limit: int64(limit)})
	if err != nil {
		return nil, eris.Wrap(err, "before")
	}

	slices.Reverse(rows) // the query returns nearest first

	return toUsers(rows), nil
}

func toUsers(rows []database.User) []entities.User {
	users := make([]entities.User, len(rows))
	for i, row := range rows {
		users[i] = toUser(row)
	}

	return users
}

// toUser maps the user without credentials: they are in another table.
func toUser(row database.User) entities.User {
	user := entities.User{
		ID:        row.ID,
		Name:      values.Username(row.Name),
		Disabled:  row.DisabledAt.Valid,
		CreatedAt: row.CreatedAt,
	}

	// The CHECK constraint keeps it valid; an unknown role would stay RoleUser, the least privileged.
	_ = user.Role.UnmarshalText([]byte(row.Role))

	return user
}
