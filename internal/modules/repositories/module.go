package repositories

import (
	"context"
	"database/sql"
	"encoding/base64"

	"github.com/LiquidCats/libraries/cfg"
	"github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/LiquidCats/libraries/logger"
	"github.com/rotisserie/eris"
	"google.golang.org/grpc"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/inbound/server"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/outbound/git"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/configs"
	app "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/repositories/migrations"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

const ModuleName = "repositories"

// Rules says who may call the services of this module.
func Rules() identity.Rules {
	return identity.Rules{
		hivev1.RepositoryService_ListRepositories_FullMethodName: identity.AtLeast(values.RoleUser),
		hivev1.RepositoryService_GetRepository_FullMethodName:    identity.AtLeast(values.RoleUser),
		hivev1.RepositoryService_CreateRepository_FullMethodName: identity.AtLeast(values.RoleAdmin),
		hivev1.RepositoryService_UpdateRepository_FullMethodName: identity.AtLeast(values.RoleAdmin),
		hivev1.RepositoryService_DeleteRepository_FullMethodName: identity.AtLeast(values.RoleAdmin),
	}
}

func Migrate(ctx context.Context, l logger.Logger, db *sql.DB) {
	l = l.With(logger.Str("module", ModuleName))

	l.Info("migrating repositories db")
	defer l.Info("repositories db migrated")

	err := sqlite.MigrateUp(ctx, db, migrations.FS)
	if err != nil {
		l.Panic("migrate repositories db", logger.Err(err))
	}
}

// Module is the repositories module, hosted by another process.
type Module struct {
	server *server.Repositories
}

// New loads the config of the module and wires it.
func New(l logger.Logger, db *sql.DB) (*Module, error) {
	config, err := cfg.Load[configs.Config](cfg.WithPrefix(ModuleName))
	if err != nil {
		return nil, eris.Wrap(err, "load repositories config")
	}

	key, err := base64.StdEncoding.DecodeString(config.EncryptionKey)
	if err != nil {
		return nil, eris.Wrap(err, "decode REPOSITORIES_ENCRYPTION_KEY")
	}

	aead, err := app.NewCipher(key)
	if err != nil {
		return nil, eris.Wrap(err, "REPOSITORIES_ENCRYPTION_KEY")
	}

	repos := app.NewRepos(database.New(db), aead, git.Remote{})

	return &Module{server: server.NewRepositories(repos, l.With(logger.Str("module", ModuleName)))}, nil
}

// AttachToGRPC implements [graceful.GRPCAttacher].
func (m *Module) AttachToGRPC(registrar grpc.ServiceRegistrar) {
	hivev1.RegisterRepositoryServiceServer(registrar, m.server)
}
