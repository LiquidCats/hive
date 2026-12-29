package main

import (
	"context"
	"os"

	"github.com/LiquidCats/libraries/cfg"
	"github.com/LiquidCats/libraries/db/v3/sqlite"
	"github.com/LiquidCats/libraries/logger"

	"github.com/LiquidCats/hive/internal/kernel/configs"
	"github.com/LiquidCats/hive/internal/modules/reconciler"
	"github.com/LiquidCats/hive/pkg/logs"
)

type config struct {
	Logs configs.Logging  `yaml:"logs" envconfig:"LOGS"`
	DB   configs.DBConfig `yaml:"db"   envconfig:"DB"`
}

func main() {
	ctx := context.Background()

	c, err := cfg.Load[config]()
	if err != nil {
		panic(err)
	}

	l := logs.New(os.Stdout, c.Logs.Level, c.Logs.AddSource)

	db, err := sqlite.Connect(ctx, sqlite.WithDatabase(c.DB.Path))
	if err != nil {
		l.Panic("connect to database", logger.Err(err))
	}
	defer db.Close()

	reconciler.Migrate(ctx, l, db)
	reconciler.Run(ctx, l, db)
}
