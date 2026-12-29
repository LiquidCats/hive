// Package reconciler hosts the modules that need the Docker socket or the git credentials.
package reconciler

import (
	"context"
	"database/sql"
	"maps"

	"github.com/LiquidCats/libraries/cfg"
	"github.com/LiquidCats/libraries/graceful"
	"github.com/LiquidCats/libraries/logger"
	"github.com/moby/moby/client"
	"google.golang.org/grpc"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/validation"
	"github.com/LiquidCats/hive/internal/modules/nodes"
	"github.com/LiquidCats/hive/internal/modules/reconciler/internal/configs"
	"github.com/LiquidCats/hive/internal/modules/repositories"
	"github.com/LiquidCats/hive/pkg/clock"
)

const ModuleName = "reconciler"

// Rules says who may call the services of the hosted modules.
func Rules() identity.Rules {
	rules := nodes.Rules()
	maps.Copy(rules, repositories.Rules())

	return rules
}

type services []graceful.GRPCAttacher

// AttachToGRPC implements [graceful.GRPCAttacher].
func (s services) AttachToGRPC(registrar grpc.ServiceRegistrar) {
	for _, module := range s {
		module.AttachToGRPC(registrar)
	}
}

func Migrate(ctx context.Context, l logger.Logger, db *sql.DB) {
	repositories.Migrate(ctx, l, db)
}

// Run serves the hosted modules until ctx ends or the process gets a stop signal.
func Run(ctx context.Context, l logger.Logger, db *sql.DB) {
	l = l.With(logger.Str("module", ModuleName))

	config, err := cfg.Load[configs.Config](cfg.WithPrefix(ModuleName))
	if err != nil {
		l.Panic("load reconciler config", logger.Err(err))
	}

	verifier, err := identity.NewVerifier(config.IdentityPublicKey, clock.New())
	if err != nil {
		l.Panic("RECONCILER_IDENTITY_PUBLIC_KEY", logger.Err(err))
	}

	dockerClient, err := client.New(client.FromEnv)
	if err != nil {
		l.Panic("create docker client", logger.Err(err))
	}
	defer dockerClient.Close()

	repos, err := repositories.New(l, db)
	if err != nil {
		l.Panic("create repositories module", logger.Err(err))
	}

	l.Info("reconciler started")
	defer l.Info("reconciler stopped")

	err = graceful.WaitContext(ctx, graceful.Signals, graceful.GRPCRunner(
		services{nodes.New(l, dockerClient), repos},
		graceful.WithGRPCPort(config.GRPC.Port),
		graceful.WithPanicReocvery(l),
		graceful.WithRequestLogger(l),
		graceful.WithUnaryInterceptor(identity.Interceptor(verifier, Rules())),
		graceful.WithUnaryInterceptor(validation.Interceptor(l)),
	))
	if err != nil {
		l.Error("reconciler failed", logger.Err(err))
	}
}
