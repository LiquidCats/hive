package main

import (
	"context"
	"os"

	"github.com/LiquidCats/libraries/cfg"

	"github.com/LiquidCats/hive/internal/kernel/configs"
	"github.com/LiquidCats/hive/internal/modules/gateway"
	"github.com/LiquidCats/hive/pkg/logs"
)

type config struct {
	Logs configs.Logging `yaml:"logs" envconfig:"LOGS"`
}

func main() {
	c, err := cfg.Load[config]()
	if err != nil {
		panic(err)
	}

	gateway.Run(context.Background(), logs.New(os.Stdout, c.Logs.Level, c.Logs.AddSource))
}
