package auth

import (
	"context"
	"database/sql"
	"slices"

	"github.com/LiquidCats/libraries/cfg"
	"github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/LiquidCats/libraries/graceful"
	"github.com/LiquidCats/libraries/logger"
	"github.com/go-webauthn/webauthn/webauthn"
	"google.golang.org/grpc"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/validation"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/inbound/server"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/auth/internal/configs"
	app "github.com/LiquidCats/hive/internal/modules/auth/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/auth/migrations"
	"github.com/LiquidCats/hive/pkg/clock"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

const ModuleName = "auth"

// Rules says who may call the services of this module.
func Rules() identity.Rules {
	return identity.Rules{
		hivev1.AuthService_CreateChallenge_FullMethodName:    identity.Public(),
		hivev1.AuthService_CreateChallengeOut_FullMethodName: identity.Public(),
		hivev1.AuthService_LoginChallenge_FullMethodName:     identity.Public(),
		hivev1.AuthService_LoginChallengeOut_FullMethodName:  identity.Public(),
		hivev1.AuthService_Logout_FullMethodName:             identity.Public(),
		// Needs a valid session instead of a token: this is where tokens come from.
		hivev1.AuthService_Authenticate_FullMethodName: identity.Public(),
		hivev1.AuthService_GetSession_FullMethodName:   identity.AtLeast(values.RoleUser),

		hivev1.UserService_ListUsers_FullMethodName:   identity.AtLeast(values.RoleOwner),
		hivev1.UserService_EnableUser_FullMethodName:  identity.AtLeast(values.RoleOwner),
		hivev1.UserService_DisableUser_FullMethodName: identity.AtLeast(values.RoleOwner),
		hivev1.UserService_SetUserRole_FullMethodName: identity.AtLeast(values.RoleOwner),
	}
}

type services struct {
	auth  *server.Auth
	users *server.Users
}

// AttachToGRPC implements [graceful.GRPCAttacher].
func (s services) AttachToGRPC(registrar grpc.ServiceRegistrar) {
	hivev1.RegisterAuthServiceServer(registrar, s.auth)
	hivev1.RegisterUserServiceServer(registrar, s.users)
}

func Migrate(ctx context.Context, l logger.Logger, db *sql.DB) {
	l = l.With(logger.Str("module", ModuleName))

	l.Info("migrating auth db")
	defer l.Info("auth db migrated")

	err := sqlite.MigrateUp(ctx, db, migrations.FS)
	if err != nil {
		l.Panic("migrate auth db", logger.Err(err))
	}
}

// Run serves the module until ctx ends or the process gets a stop signal.
func Run(ctx context.Context, l logger.Logger, db *sql.DB) {
	l = l.With(logger.Str("module", ModuleName))

	config, err := cfg.Load[configs.Config](cfg.WithPrefix(ModuleName))
	if err != nil {
		l.Panic("load auth config", logger.Err(err))
	}

	wn, err := webauthn.New(&webauthn.Config{
		RPDisplayName: config.RPDisplayName,
		RPID:          config.RPID,
		RPOrigins:     slices.Clone(config.RPOrigins),
		// Stored ceremonies carry an expiry; reject responses that arrive after it.
		Timeouts: webauthn.TimeoutsConfig{
			Login:        webauthn.TimeoutConfig{Enforce: true},
			Registration: webauthn.TimeoutConfig{Enforce: true},
		},
	})
	if err != nil {
		l.Panic("create webauthn", logger.Err(err))
	}

	signer, err := identity.NewSigner(config.IdentityPrivateKey, clock.New())
	if err != nil {
		l.Panic("AUTH_IDENTITY_PRIVATE_KEY", logger.Err(err))
	}

	queries := database.New(db)
	tx := sqlite.NewSqlcTxManager(db, func(tx *sql.Tx) database.Querier { return queries.WithTx(tx) })

	l.Info("auth started")
	defer l.Info("auth stopped")

	err = graceful.WaitContext(ctx, graceful.Signals, graceful.GRPCRunner(
		services{
			auth: server.NewAuth(
				app.NewAuth(wn, queries, tx, clock.New(), config.SessionTTL), signer, l, config.SessionTTL,
			),
			users: server.NewUsers(app.NewUsers(queries, tx), l),
		},
		graceful.WithGRPCPort(config.GRPC.Port),
		graceful.WithPanicReocvery(l),
		graceful.WithRequestLogger(l),
		graceful.WithUnaryInterceptor(identity.Interceptor(signer.Verifier(), Rules())),
		graceful.WithUnaryInterceptor(validation.Interceptor(l)),
	))
	if err != nil {
		l.Error("auth failed", logger.Err(err))
	}
}
