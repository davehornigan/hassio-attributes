package config

type ServerConfig struct {
	Port int `env:"APP_PORT" envDefault:"8080"`
}
