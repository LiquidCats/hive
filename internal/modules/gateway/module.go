// Package gateway is the only process browsers reach: it routes the HTTP API to the gRPC services.
package gateway

import (
	"context"

	"github.com/LiquidCats/libraries/cfg"
	"github.com/LiquidCats/libraries/graceful"
	"github.com/LiquidCats/libraries/logger"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/LiquidCats/hive/internal/modules/gateway/internal/configs"
	"github.com/LiquidCats/hive/internal/modules/gateway/internal/server"
)

const ModuleName = "gateway"

// Run serves the API until ctx ends or the process gets a stop signal.
func Run(ctx context.Context, l logger.Logger) {
	l = l.With(logger.Str("module", ModuleName))

	config, err := cfg.Load[configs.Config](cfg.WithPrefix(ModuleName))
	if err != nil {
		l.Panic("load gateway config", logger.Err(err))
	}

	// Plain text: the services must share a private (encrypted overlay) network.
	plain := grpc.WithTransportCredentials(insecure.NewCredentials())

	authConn, err := grpc.NewClient(config.AuthAddr, plain,
		grpc.WithChainUnaryInterceptor(server.ForwardSession, server.ForwardIdentity))
	if err != nil {
		l.Panic("create auth client", logger.Err(err))
	}
	defer authConn.Close()

	reconcilerConn, err := grpc.NewClient(config.ReconcilerAddr, plain,
		grpc.WithChainUnaryInterceptor(server.ForwardIdentity))
	if err != nil {
		l.Panic("create reconciler client", logger.Err(err))
	}
	defer reconcilerConn.Close()

	handler, err := server.New(ctx, l, authConn, reconcilerConn, config.TrustedOrigins)
	if err != nil {
		l.Panic("create gateway", logger.Err(err))
	}

	l.Info("gateway started")
	defer l.Info("gateway stopped")

	err = graceful.WaitContext(ctx, graceful.Signals, graceful.Server(
		handler,
		graceful.WithPort(config.HTTP.Port),
		graceful.WithReadTimeout(config.HTTP.ReadTimeout),
		graceful.WithWriteTimeout(config.HTTP.WriteTimeout),
	))
	if err != nil {
		l.Error("gateway failed", logger.Err(err))
	}
}
