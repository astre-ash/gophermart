package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const (
	defaultRunAddress = ":8080"
	defaultLogLevel   = "info"
)

var (
	ErrEmptyRunAddress   = errors.New("run address cannot be empty")
	ErrEmptyDatabaseURI  = errors.New("database URI cannot be empty")
	ErrInvalidAccrualURL = errors.New("invalid accrual system address")
)

type Config struct {
	RunAddress           string
	DatabaseURI          string
	AccrualSystemAddress string
	LogLevel             string
}

type LookupEnvFunc func(key string) (string, bool)

func Load(args []string, lookupEnv LookupEnvFunc) (Config, error) {
	cfg := Config{
		RunAddress: defaultRunAddress,
		LogLevel:   defaultLogLevel,
	}

	fs := flag.NewFlagSet("gophermart", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.RunAddress, "a", defaultRunAddress, "HTTP server listen address")
	fs.StringVar(&cfg.DatabaseURI, "d", "", "PostgreSQL connection URI")
	fs.StringVar(&cfg.AccrualSystemAddress, "r", "", "accrual system base URL")

	if err := fs.Parse(args); err != nil {
		return Config{}, fmt.Errorf("parse flags: %w", err)
	}

	if lookupEnv != nil {
		if val, ok := lookupEnv("RUN_ADDRESS"); ok && strings.TrimSpace(val) != "" {
			cfg.RunAddress = val
		}

		if val, ok := lookupEnv("DATABASE_URI"); ok && strings.TrimSpace(val) != "" {
			cfg.DatabaseURI = val
		}

		if val, ok := lookupEnv("ACCRUAL_SYSTEM_ADDRESS"); ok && strings.TrimSpace(val) != "" {
			cfg.AccrualSystemAddress = val
		}

		if val, ok := lookupEnv("LOG_LEVEL"); ok && strings.TrimSpace(val) != "" {
			cfg.LogLevel = strings.ToLower(strings.TrimSpace(val))
		}
	}

	cfg.RunAddress = strings.TrimSpace(cfg.RunAddress)
	cfg.DatabaseURI = strings.TrimSpace(cfg.DatabaseURI)
	cfg.AccrualSystemAddress = strings.TrimRight(strings.TrimSpace(cfg.AccrualSystemAddress), "/")

	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config: %w", err)
	}

	return cfg, nil
}

func (c Config) Validate() error {
	if c.RunAddress == "" {
		return ErrEmptyRunAddress
	}
	if c.DatabaseURI == "" {
		return ErrEmptyDatabaseURI
	}
	if c.AccrualSystemAddress != "" {
		u, err := url.Parse(c.AccrualSystemAddress)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%w: %q", ErrInvalidAccrualURL, c.AccrualSystemAddress)
		}
	}

	return nil
}
