package configs

type DBConfig struct {
	// No envconfig tag: envconfig falls back to the bare tag name, and $PATH is always set.
	Path string `default:"hive.db" yaml:"path"`
}
