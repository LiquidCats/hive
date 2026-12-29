package server_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"
	"uuid"

	db "github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/LiquidCats/libraries/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/inbound/server"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	app "github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/auth/migrations"
	"github.com/LiquidCats/hive/pkg/clock"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
	"github.com/LiquidCats/hive/tests/grpctest"
)

// hive is an auth server with one user for each role, named after it, and one pending user.
type hive struct {
	*grpctest.Server

	queries *database.Queries
	users   hivev1.UserServiceClient
	authc   hivev1.AuthServiceClient
	ids     map[string]values.UserID
}

func newHive(t *testing.T) *hive {
	t.Helper()

	ctx := t.Context()

	// :memory: is per connection; Connect defaults to a single one.
	conn, err := db.Connect(ctx, db.WithDatabase(":memory:"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.MigrateUp(ctx, conn, migrations.FS))

	log := logger.NewSlogAdapter(io.Discard)
	queries := database.New(conn)
	tx := db.NewSqlcTxManager(conn, func(tx *sql.Tx) database.Querier { return queries.WithTx(tx) })
	// Sessions are inserted directly, so no WebAuthn ceremony runs and Auth needs no *webauthn.WebAuthn.
	authn := app.NewAuth(nil, queries, tx, clock.New(), time.Hour)

	srv := grpctest.Serve(t, auth.Rules(), func(r grpc.ServiceRegistrar) {
		hivev1.RegisterUserServiceServer(r, server.NewUsers(app.NewUsers(queries, tx), log))
		hivev1.RegisterAuthServiceServer(r, server.NewAuth(authn, grpctest.Signer(t), log, time.Hour))
	})

	h := &hive{
		Server: srv, queries: queries, ids: map[string]values.UserID{},
		users: hivev1.NewUserServiceClient(srv.Conn), authc: hivev1.NewAuthServiceClient(srv.Conn),
	}

	// Created in this order, the first one is the owner and the rest are pending users.
	for _, name := range []string{"owner", "admin", "user", "pending"} {
		user, createErr := queries.CreateUser(ctx, database.CreateUserParams{ID: uuid.NewV7(), Name: name})
		require.NoError(t, createErr)
		h.ids[name] = user.ID

		if name == "admin" || name == "user" {
			_, createErr = queries.EnableUserByID(ctx, user.ID)
			require.NoError(t, createErr)
		}
	}

	_, err = queries.SetUserRoleByID(ctx, database.SetUserRoleByIDParams{Role: "admin", ID: h.ids["admin"]})
	require.NoError(t, err)

	return h
}

// as calls as the user named after their role.
func (h *hive) as(t *testing.T, name string) context.Context {
	t.Helper()

	var role values.Role
	require.NoError(t, role.UnmarshalText([]byte(name)))

	return h.As(t, h.ids[name], role)
}

// id returns the ID of a named user, or the name itself if there is none.
func (h *hive) id(name string) string {
	if id, ok := h.ids[name]; ok {
		return id.String()
	}

	return name
}

func TestUsers_Access(t *testing.T) {
	t.Parallel()

	list := func(ctx context.Context, h *hive, _ string) error {
		_, err := h.users.ListUsers(ctx, &hivev1.ListUsersRequest{})

		return err
	}
	enable := func(ctx context.Context, h *hive, id string) error {
		_, err := h.users.EnableUser(ctx, &hivev1.EnableUserRequest{Id: id})

		return err
	}
	disable := func(ctx context.Context, h *hive, id string) error {
		_, err := h.users.DisableUser(ctx, &hivev1.DisableUserRequest{Id: id})

		return err
	}
	setRole := func(role string) func(context.Context, *hive, string) error {
		return func(ctx context.Context, h *hive, id string) error {
			_, err := h.users.SetUserRole(ctx, &hivev1.SetUserRoleRequest{Id: id, Role: role})

			return err
		}
	}

	tests := []struct {
		name       string
		as         string
		call       func(ctx context.Context, h *hive, target string) error
		target     string // a user name, or a raw ID
		wantStatus int
		wantCode   string
	}{
		{name: "user cannot list users", as: "user", call: list, wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "admin cannot list users", as: "admin", call: list, wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "owner lists users", as: "owner", call: list, wantStatus: http.StatusOK},

		{name: "user cannot approve", as: "user", call: enable, target: "pending",
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "admin cannot approve", as: "admin", call: enable, target: "pending",
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "owner approves", as: "owner", call: enable, target: "pending", wantStatus: http.StatusOK},
		{name: "approve unknown user", as: "owner", call: enable, target: uuid.NewV7().String(),
			wantStatus: http.StatusNotFound, wantCode: "user_not_found"},
		{name: "approve malformed id", as: "owner", call: enable, target: "not-a-uuid",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},

		{name: "admin cannot disable", as: "admin", call: disable, target: "user",
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "owner disables", as: "owner", call: disable, target: "user", wantStatus: http.StatusOK},
		{name: "owner cannot disable self", as: "owner", call: disable, target: "owner",
			wantStatus: http.StatusBadRequest, wantCode: "cannot_manage_self"},
		{name: "disable malformed id", as: "owner", call: disable, target: "not-a-uuid",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},

		{name: "user cannot set role", as: "user", call: setRole("admin"), target: "user",
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "admin cannot set role", as: "admin", call: setRole("admin"), target: "user",
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "owner sets role", as: "owner", call: setRole("admin"), target: "user", wantStatus: http.StatusOK},
		{name: "pending user cannot get a role", as: "owner", call: setRole("admin"), target: "pending",
			wantStatus: http.StatusConflict, wantCode: "user_disabled"},
		{name: "owner cannot change self", as: "owner", call: setRole("user"), target: "owner",
			wantStatus: http.StatusBadRequest, wantCode: "cannot_manage_self"},
		{name: "owner is not assignable", as: "owner", call: setRole("owner"), target: "user",
			wantStatus: http.StatusBadRequest, wantCode: "invalid_role"},
		{name: "unknown role", as: "owner", call: setRole("root"), target: "user",
			wantStatus: http.StatusBadRequest, wantCode: "invalid_role"},
		{name: "role malformed id", as: "owner", call: setRole("admin"), target: "not-a-uuid",
			wantStatus: http.StatusBadRequest, wantCode: "bad_request"},
		{name: "role unknown user", as: "owner", call: setRole("admin"), target: uuid.NewV7().String(),
			wantStatus: http.StatusNotFound, wantCode: "user_not_found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := newHive(t)

			status, code, msg := grpctest.Result(tt.call(h.as(t, tt.as), h, h.id(tt.target)))

			assert.Equal(t, tt.wantStatus, status, msg)
			assert.Equal(t, tt.wantCode, code)
		})
	}
}

func TestUsers_NoToken(t *testing.T) {
	t.Parallel()

	h := newHive(t)

	_, err := h.users.ListUsers(t.Context(), &hivev1.ListUsersRequest{})

	status, code, _ := grpctest.Result(err)
	assert.Equal(t, http.StatusUnauthorized, status)
	assert.Equal(t, "unauthenticated", code)
}

func TestListUsers_RolesAndPagination(t *testing.T) {
	t.Parallel()

	h := newHive(t) // 4 users
	ctx := h.as(t, "owner")

	for i := range 9 {
		_, err := h.queries.CreateUser(ctx, database.CreateUserParams{ID: uuid.NewV7(), Name: fmt.Sprintf("extra%d", i)})
		require.NoError(t, err)
	}

	page, err := h.users.ListUsers(ctx, &hivev1.ListUsersRequest{})
	require.NoError(t, err)
	require.Len(t, page.GetUsers(), 10)
	assert.Equal(t, "after:"+page.GetUsers()[9].GetId(), page.GetNextCursor())
	assert.Nil(t, page.PreviousCursor)

	for i, want := range []struct {
		name, role string
		disabled   bool
	}{{"owner", "owner", false}, {"admin", "admin", false}, {"user", "user", false}, {"pending", "user", true}} {
		got := page.GetUsers()[i]
		assert.Equal(t, want.name, got.GetUsername())
		assert.Equal(t, want.role, got.GetRole())
		assert.Equal(t, want.disabled, got.GetDisabled())
		assert.WithinDuration(t, time.Now(), got.GetCreatedAt().AsTime(), time.Minute)
	}

	last, err := h.users.ListUsers(ctx, &hivev1.ListUsersRequest{Cursor: page.NextCursor})
	require.NoError(t, err)
	require.Len(t, last.GetUsers(), 3)
	assert.Nil(t, last.NextCursor)
	assert.Equal(t, "extra8", last.GetUsers()[2].GetUsername())
	assert.Equal(t, "before:"+last.GetUsers()[0].GetId(), last.GetPreviousCursor())

	back, err := h.users.ListUsers(ctx, &hivev1.ListUsersRequest{Cursor: last.PreviousCursor})
	require.NoError(t, err)
	assert.Equal(t, page.GetUsers()[0].GetId(), back.GetUsers()[0].GetId())
	assert.Len(t, back.GetUsers(), 10)

	_, err = h.users.ListUsers(ctx, &hivev1.ListUsersRequest{Cursor: new("not-a-cursor")})
	status, code, _ := grpctest.Result(err)
	assert.Equal(t, http.StatusBadRequest, status)
	assert.Equal(t, "bad_request", code)
}

func TestAuthenticate(t *testing.T) {
	t.Parallel()

	h := newHive(t)
	ctx := t.Context()

	// The same hash Auth stores; the raw value is what the cookie holds.
	require.NoError(t, h.queries.CreateSession(ctx, database.CreateSessionParams{
		TokenHash: hashToken("cookie"), UserID: h.ids["admin"], ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}))

	resp, err := h.authc.Authenticate(metadata.AppendToOutgoingContext(ctx, identity.SessionKey, "cookie"),
		&hivev1.AuthenticateRequest{})
	require.NoError(t, err)

	got, err := h.Signer.Verifier().Verify(resp.GetIdentityToken())
	require.NoError(t, err)
	assert.Equal(t, identity.Identity{UserID: h.ids["admin"], Role: values.RoleAdmin}, got)

	for name, bad := range map[string]context.Context{
		"no session":      ctx,
		"unknown session": metadata.AppendToOutgoingContext(ctx, identity.SessionKey, "other"),
		"two sessions": metadata.AppendToOutgoingContext(ctx, identity.SessionKey, "cookie",
			identity.SessionKey, "cookie"),
	} {
		_, err = h.authc.Authenticate(bad, &hivev1.AuthenticateRequest{})
		status, code, _ := grpctest.Result(err)
		assert.Equal(t, http.StatusUnauthorized, status, name)
		assert.Equal(t, "unauthenticated", code, name)
	}
}

// hashToken mirrors how Auth stores session values.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}
