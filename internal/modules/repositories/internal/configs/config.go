package configs

type Config struct {
	// EncryptionKey is the base64 32-byte AES-256 key sealing repository secrets at rest.
	EncryptionKey string `yaml:"encryption_key" envconfig:"ENCRYPTION_KEY"`
}
