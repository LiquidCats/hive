package configs

type GRPC struct {
	Port string `default:"50051" yaml:"port" envconfig:"PORT"`
}
