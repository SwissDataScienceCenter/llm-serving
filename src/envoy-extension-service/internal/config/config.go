// Package config provides configuration loading via koanf.
package config

import (
	"fmt"
	"strings"
	"time"

	"github.com/knadh/koanf/parsers/toml"
	"github.com/knadh/koanf/providers/env/v2"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// Config holds the runtime configuration for the extension service.
type Config struct {
	Debug bool `koanf:"debug"`

	GRPC struct {
		Host string `koanf:"host"`
		Port string `koanf:"port"`
	} `koanf:"grpc"`

	OpenMeter struct {
		URL        string `koanf:"url"`
		ApiSecret  string `koanf:"api_secret"`
		FeatureKey string `koanf:"feature_key"`
	} `koanf:"openmeter"`

	Auth struct {
		Enabled           bool          `koanf:"enabled"`
		DefaultExpiration time.Duration `koanf:"default_expiration"`
		KeyPrefix         string        `koanf:"key_prefix"`
		DB                struct {
			Host     string `koanf:"host"`
			Port     int    `koanf:"port"`
			DBName   string `koanf:"dbname"`
			User     string `koanf:"user"`
			Password string `koanf:"password"`
		} `koanf:"db"`

		JWKS struct {
			Url       string `koanf:"url"`
			IssuerUrl string `koanf:"issuer_url"`
			Algorithm string `koanf:"algorithm"`
		} `koanf:"jwks"`
	} `koanf:"auth"`
}

// Load reads configuration from an optional file and environment variables,
// with environment variables taking precedence over file values.
func Load(path string) (*Config, error) {
	k := koanf.New(".")

	// File (optional). If path is empty, only env is used.
	if path != "" {
		if err := k.Load(file.Provider(path), toml.Parser()); err != nil {
			return nil, fmt.Errorf("loading config file %q: %w", path, err)
		}
	}

	// Environment variables. Env vars override file values.
	// e.g. GRPC__HOST -> grpc.host, OPENMETER__API_SECRET -> openmeter.api_secret
	if err := k.Load(env.Provider(".", env.Opt{
		Prefix: "ENVOYEXT__",
		TransformFunc: func(s, v string) (string, any) {
			return strings.ReplaceAll(strings.ToLower(strings.TrimPrefix(s, "ENVOYEXT__")), "__", "."), v
		},
	}), nil); err != nil {
		return nil, fmt.Errorf("loading env config: %w", err)
	}

	var cfg Config
	if err := k.Unmarshal("", &cfg); err != nil {
		return nil, fmt.Errorf("unmarshalling config: %w", err)
	}
	return &cfg, nil
}

func (c *Config) ConnStr() string {
	return fmt.Sprintf(
		"host=%s port=%d dbname=%s user=%s password=%s sslmode=disable timezone=UTC",
		c.Auth.DB.Host,
		c.Auth.DB.Port,
		c.Auth.DB.DBName,
		c.Auth.DB.User,
		c.Auth.DB.Password,
	)

}
