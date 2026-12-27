// Package config provides application configuration loading and validation
// from command-line flags and environment variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultRunAddress          = ":8080"
	defaultLogLevel            = "info"
	defaultTokenTTL            = 24 * time.Hour
	defaultAccrualPollInterval = 1 * time.Second
	defaultAccrualWorkers      = 5
)

var (
	// ErrEmptyRunAddress is returned when the HTTP server listen address is empty.
	ErrEmptyRunAddress = errors.New("run address cannot be empty")

	// ErrEmptyDatabaseURI is returned when the PostgreSQL connection URI is not provided.
	ErrEmptyDatabaseURI = errors.New("database URI cannot be empty")

	// ErrEmptyJWTSecret is returned when the JWT signing secret is missing or required in secure mode.
	ErrEmptyJWTSecret = errors.New("JWT secret cannot be empty")

	// ErrInvalidAccrualURL is returned when the accrual system address is not a valid HTTP or HTTPS URL.
	ErrInvalidAccrualURL = errors.New("invalid accrual system address")

	// ErrInvalidTokenTTL is returned when TOKEN_TTL cannot be parsed or is non-positive.
	ErrInvalidTokenTTL = errors.New("invalid token TTL")

	// ErrInvalidCookieConfig is returned when cookie settings cannot be parsed.
	ErrInvalidCookieConfig = errors.New("invalid cookie configuration")

	// ErrInvalidWorkerConfig is returned when accrual worker polling parameters are invalid.
	ErrInvalidWorkerConfig = errors.New("invalid accrual worker configuration")
)

// Config holds the runtime configuration for the Gophermart service.
type Config struct {
	// RunAddress is the TCP address and port for the HTTP server (flag -a, env RUN_ADDRESS).
	RunAddress string

	// DatabaseURI is the PostgreSQL connection string (flag -d, env DATABASE_URI).
	DatabaseURI string

	// AccrualSystemAddress is the base URL of the external accrual system (flag -r, env ACCRUAL_SYSTEM_ADDRESS).
	AccrualSystemAddress string

	// LogLevel sets the minimum logging severity (env LOG_LEVEL: debug, info, warn, error).
	LogLevel string

	// JWTSecret is the HMAC signing key for authentication tokens (env JWT_SECRET).
	// When omitted in Load while CookieSecure is false, an ephemeral random secret is generated.
	JWTSecret string

	// JWTSecretEphemeral reports whether JWTSecret was generated automatically for the current process.
	JWTSecretEphemeral bool

	// TokenTTL sets the lifetime of issued JWT access tokens (env TOKEN_TTL).
	TokenTTL time.Duration

	// CookieSecure sets the Secure attribute on authentication cookies for HTTPS environments (env COOKIE_SECURE).
	// When true, an explicit non-empty JWT_SECRET is required.
	CookieSecure bool

	// AccrualPollInterval defines how often the background worker polls pending orders (env ACCRUAL_POLL_INTERVAL).
	AccrualPollInterval time.Duration

	// AccrualWorkers defines the concurrency of background accrual requests (env ACCRUAL_WORKERS).
	AccrualWorkers int
}

// LookupEnvFunc resolves an environment variable by key and reports whether it exists.
type LookupEnvFunc func(key string) (string, bool)

// Load parses configuration from CLI arguments and environment variables.
// Precedence order from highest to lowest is: CLI flags, non-empty environment
// variables, and built-in defaults. If JWT_SECRET is unset or blank when CookieSecure
// is false, Load generates a random 256-bit ephemeral secret.
func Load(args []string, lookupEnv LookupEnvFunc) (Config, error) {
	cfg := Config{
		RunAddress:          defaultRunAddress,
		LogLevel:            defaultLogLevel,
		TokenTTL:            defaultTokenTTL,
		AccrualPollInterval: defaultAccrualPollInterval,
		AccrualWorkers:      defaultAccrualWorkers,
	}

	fs := flag.NewFlagSet("gophermart", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.RunAddress, "a", defaultRunAddress, "HTTP server listen address")
	fs.StringVar(&cfg.DatabaseURI, "d", "", "PostgreSQL connection URI")
	fs.StringVar(&cfg.AccrualSystemAddress, "r", "", "accrual system base URL")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(os.Stderr)
			fs.Usage()
		}
		return Config{}, fmt.Errorf("parse flags: %w", err)
	}

	setFlags := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		setFlags[f.Name] = true
	})

	if lookupEnv != nil {
		if !setFlags["a"] {
			if val, ok := lookupEnv("RUN_ADDRESS"); ok && strings.TrimSpace(val) != "" {
				cfg.RunAddress = val
			}
		}

		if !setFlags["d"] {
			if val, ok := lookupEnv("DATABASE_URI"); ok && strings.TrimSpace(val) != "" {
				cfg.DatabaseURI = val
			}
		}

		if !setFlags["r"] {
			if val, ok := lookupEnv("ACCRUAL_SYSTEM_ADDRESS"); ok && strings.TrimSpace(val) != "" {
				cfg.AccrualSystemAddress = val
			}
		}

		if val, ok := lookupEnv("LOG_LEVEL"); ok && strings.TrimSpace(val) != "" {
			cfg.LogLevel = strings.ToLower(strings.TrimSpace(val))
		}

		if val, ok := lookupEnv("JWT_SECRET"); ok && strings.TrimSpace(val) != "" {
			cfg.JWTSecret = val
		}

		if val, ok := lookupEnv("TOKEN_TTL"); ok && strings.TrimSpace(val) != "" {
			ttl, err := time.ParseDuration(strings.TrimSpace(val))
			if err != nil {
				return Config{}, fmt.Errorf("%w: %w", ErrInvalidTokenTTL, err)
			}
			cfg.TokenTTL = ttl
		}

		if val, ok := lookupEnv("COOKIE_SECURE"); ok && strings.TrimSpace(val) != "" {
			secure, err := strconv.ParseBool(strings.TrimSpace(val))
			if err != nil {
				return Config{}, fmt.Errorf("%w: %w", ErrInvalidCookieConfig, err)
			}
			cfg.CookieSecure = secure
		}

		if val, ok := lookupEnv("ACCRUAL_POLL_INTERVAL"); ok && strings.TrimSpace(val) != "" {
			d, err := time.ParseDuration(strings.TrimSpace(val))
			if err != nil {
				return Config{}, fmt.Errorf("%w: %w", ErrInvalidWorkerConfig, err)
			}
			cfg.AccrualPollInterval = d
		}

		if val, ok := lookupEnv("ACCRUAL_WORKERS"); ok && strings.TrimSpace(val) != "" {
			n, err := strconv.Atoi(strings.TrimSpace(val))
			if err != nil {
				return Config{}, fmt.Errorf("%w: %w", ErrInvalidWorkerConfig, err)
			}
			cfg.AccrualWorkers = n
		}
	}

	if strings.TrimSpace(cfg.JWTSecret) == "" {
		var secret [32]byte
		_, _ = rand.Read(secret[:])
		cfg.JWTSecret = hex.EncodeToString(secret[:])
		cfg.JWTSecretEphemeral = true
	}

	cfg.RunAddress = strings.TrimSpace(cfg.RunAddress)
	cfg.DatabaseURI = strings.TrimSpace(cfg.DatabaseURI)
	cfg.AccrualSystemAddress = strings.TrimRight(strings.TrimSpace(cfg.AccrualSystemAddress), "/")

	if err := cfg.Validate(); err != nil {
		return Config{}, fmt.Errorf("validate config: %w", err)
	}

	return cfg, nil
}

// Validate verifies that required configuration fields are set and well-formed.
func (c Config) Validate() error {
	if c.RunAddress == "" {
		return ErrEmptyRunAddress
	}

	if c.DatabaseURI == "" {
		return ErrEmptyDatabaseURI
	}

	if strings.TrimSpace(c.JWTSecret) == "" || (c.CookieSecure && c.JWTSecretEphemeral) {
		return ErrEmptyJWTSecret
	}

	if c.AccrualSystemAddress != "" {
		u, err := url.Parse(c.AccrualSystemAddress)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%w: %q", ErrInvalidAccrualURL, c.AccrualSystemAddress)
		}
	}

	if c.TokenTTL <= 0 {
		return ErrInvalidTokenTTL
	}

	if c.AccrualPollInterval <= 0 || c.AccrualWorkers <= 0 {
		return ErrInvalidWorkerConfig
	}

	return nil
}
