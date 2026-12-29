package configs

import (
	"time"

	"github.com/LiquidCats/hive/internal/kernel/configs"
)

type Config struct {
	RPDisplayName string        `yaml:"rp_display_name" envconfig:"RP_DISPLAY_NAME"`
	RPID          string        `yaml:"rp_id" envconfig:"RP_ID"`
	RPOrigins     []string      `yaml:"rp_origins" envconfig:"RP_ORIGINS"`
	SessionTTL    time.Duration `default:"24h" yaml:"session_ttl" envconfig:"SESSION_TTL"`
	// IdentityPrivateKey is the base64 32-byte Ed25519 seed that signs identity tokens.
	IdentityPrivateKey string       `yaml:"identity_private_key" envconfig:"IDENTITY_PRIVATE_KEY"`
	GRPC               configs.GRPC `yaml:"grpc" envconfig:"GRPC"`
}
