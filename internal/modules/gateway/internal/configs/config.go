package configs

import "github.com/LiquidCats/hive/internal/kernel/configs"

type Config struct {
	HTTP configs.HTTP `yaml:"http" envconfig:"HTTP"`
	// AuthAddr and ReconcilerAddr are the host:port of the gRPC servers.
	AuthAddr       string `default:"auth:50051" yaml:"auth_addr" envconfig:"AUTH_ADDR"`
	ReconcilerAddr string `default:"reconciler:50051" yaml:"reconciler_addr" envconfig:"RECONCILER_ADDR"`
	// TrustedOrigins are the web app origins that may send cross-origin requests.
	TrustedOrigins []string `yaml:"trusted_origins" envconfig:"TRUSTED_ORIGINS"`
}
