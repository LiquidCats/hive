package configs

import "github.com/LiquidCats/hive/internal/kernel/configs"

type Config struct {
	// IdentityPublicKey is the base64 32-byte Ed25519 key that verifies the identity tokens of auth.
	IdentityPublicKey string       `yaml:"identity_public_key" envconfig:"IDENTITY_PUBLIC_KEY"`
	GRPC              configs.GRPC `yaml:"grpc" envconfig:"GRPC"`
}
