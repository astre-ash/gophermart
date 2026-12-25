package config_test

import (
	"flag"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/config"
)

func mapLookup(env map[string]string) config.LookupEnvFunc {
	return func(key string) (string, bool) {
		val, ok := env[key]
		return val, ok
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		args      []string
		lookupEnv config.LookupEnvFunc
		want      config.Config
		wantErr   bool
		wantErrIs error
	}{
		{
			name: "defaults with required database URI via flag and JWT secret via env",
			args: []string{"-d", "postgres://user:pass@localhost:5432/gophermart"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			want: config.Config{
				RunAddress:           ":8080",
				DatabaseURI:          "postgres://user:pass@localhost:5432/gophermart",
				AccrualSystemAddress: "",
				LogLevel:             "info",
				JWTSecret:            "test-secret",
				TokenTTL:             24 * time.Hour,
				CookieSecure:         false,
				AccrualPollInterval:  1 * time.Second,
				AccrualWorkers:       5,
			},
		},
		{
			name: "all values provided via flags with trailing slash trimmed",
			args: []string{
				"-a", "127.0.0.1:9090",
				"-d", "postgres://localhost:5432/db",
				"-r", "http://localhost:8081/",
			},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			want: config.Config{
				RunAddress:           "127.0.0.1:9090",
				DatabaseURI:          "postgres://localhost:5432/db",
				AccrualSystemAddress: "http://localhost:8081",
				LogLevel:             "info",
				JWTSecret:            "test-secret",
				TokenTTL:             24 * time.Hour,
				CookieSecure:         false,
				AccrualPollInterval:  1 * time.Second,
				AccrualWorkers:       5,
			},
		},
		{
			name: "flags override env and env overrides defaults",
			args: []string{
				"-a", ":9000",
				"-d", "postgres://flag-db",
				"-r", "http://flag-accrual:8080/",
			},
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS":            ":7070",
				"DATABASE_URI":           "postgres://env-db",
				"ACCRUAL_SYSTEM_ADDRESS": "https://accrual.internal/",
				"LOG_LEVEL":              "DEBUG",
				"JWT_SECRET":             "super-secret-key",
				"TOKEN_TTL":              "2h",
				"COOKIE_SECURE":          "true",
				"ACCRUAL_POLL_INTERVAL":  "500ms",
				"ACCRUAL_WORKERS":        "8",
			}),
			want: config.Config{
				RunAddress:           ":9000",
				DatabaseURI:          "postgres://flag-db",
				AccrualSystemAddress: "http://flag-accrual:8080",
				LogLevel:             "debug",
				JWTSecret:            "super-secret-key",
				TokenTTL:             2 * time.Hour,
				CookieSecure:         true,
				AccrualPollInterval:  500 * time.Millisecond,
				AccrualWorkers:       8,
			},
		},
		{
			name: "env used when flags are omitted",
			args: nil,
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS":            ":7070",
				"DATABASE_URI":           "postgres://env-db",
				"ACCRUAL_SYSTEM_ADDRESS": "https://accrual.internal/",
				"JWT_SECRET":             "super-secret-key",
				"COOKIE_SECURE":          "false",
			}),
			want: config.Config{
				RunAddress:           ":7070",
				DatabaseURI:          "postgres://env-db",
				AccrualSystemAddress: "https://accrual.internal",
				LogLevel:             "info",
				JWTSecret:            "super-secret-key",
				TokenTTL:             24 * time.Hour,
				CookieSecure:         false,
				AccrualPollInterval:  1 * time.Second,
				AccrualWorkers:       5,
			},
		},
		{
			name: "explicit flag equal to default overrides env",
			args: []string{"-a", ":8080", "-d", "postgres://flag-db"},
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS": ":7070",
				"JWT_SECRET":  "test-secret",
			}),
			want: config.Config{
				RunAddress:          ":8080",
				DatabaseURI:         "postgres://flag-db",
				LogLevel:            "info",
				JWTSecret:           "test-secret",
				TokenTTL:            24 * time.Hour,
				AccrualPollInterval: 1 * time.Second,
				AccrualWorkers:      5,
			},
		},
		{
			name: "explicit empty run address flag overrides env and returns ErrEmptyRunAddress",
			args: []string{"-a", "", "-d", "postgres://flag-db"},
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS": ":7070",
				"JWT_SECRET":  "test-secret",
			}),
			wantErrIs: config.ErrEmptyRunAddress,
		},
		{
			name: "whitespace env does not override valid flag",
			args: []string{"-a", ":9000", "-d", "postgres://flag-db"},
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS": "   ",
				"JWT_SECRET":  "test-secret",
			}),
			want: config.Config{
				RunAddress:          ":9000",
				DatabaseURI:         "postgres://flag-db",
				LogLevel:            "info",
				JWTSecret:           "test-secret",
				TokenTTL:            24 * time.Hour,
				AccrualPollInterval: 1 * time.Second,
				AccrualWorkers:      5,
			},
		},
		{
			name: "missing database URI returns ErrEmptyDatabaseURI",
			args: nil,
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			wantErrIs: config.ErrEmptyDatabaseURI,
		},
		{
			name: "missing JWT secret with COOKIE_SECURE=true returns ErrEmptyJWTSecret",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"COOKIE_SECURE": "true",
			}),
			wantErrIs: config.ErrEmptyJWTSecret,
		},
		{
			name: "empty run address via flag returns ErrEmptyRunAddress",
			args: []string{"-a", "", "-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			wantErrIs: config.ErrEmptyRunAddress,
		},
		{
			name: "invalid accrual URL without scheme returns ErrInvalidAccrualURL",
			args: []string{"-d", "postgres://db", "-r", "not-a-url"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			wantErrIs: config.ErrInvalidAccrualURL,
		},
		{
			name: "invalid accrual URL scheme returns ErrInvalidAccrualURL",
			args: []string{"-d", "postgres://db", "-r", "ftp://localhost:8081"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			wantErrIs: config.ErrInvalidAccrualURL,
		},
		{
			name: "invalid accrual URL missing host returns ErrInvalidAccrualURL",
			args: []string{"-d", "postgres://db", "-r", "http://"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
			}),
			wantErrIs: config.ErrInvalidAccrualURL,
		},
		{
			name: "invalid token TTL format returns ErrInvalidTokenTTL",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
				"TOKEN_TTL":  "not-a-duration",
			}),
			wantErrIs: config.ErrInvalidTokenTTL,
		},
		{
			name: "non-positive token TTL returns ErrInvalidTokenTTL",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "test-secret",
				"TOKEN_TTL":  "-5m",
			}),
			wantErrIs: config.ErrInvalidTokenTTL,
		},
		{
			name: "invalid cookie secure value returns ErrInvalidCookieConfig",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET":    "test-secret",
				"COOKIE_SECURE": "not-a-bool",
			}),
			wantErrIs: config.ErrInvalidCookieConfig,
		},
		{
			name: "invalid worker count returns ErrInvalidWorkerConfig",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET":      "test-secret",
				"ACCRUAL_WORKERS": "0",
			}),
			wantErrIs: config.ErrInvalidWorkerConfig,
		},
		{
			name: "invalid poll interval returns ErrInvalidWorkerConfig",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET":            "test-secret",
				"ACCRUAL_POLL_INTERVAL": "bad",
			}),
			wantErrIs: config.ErrInvalidWorkerConfig,
		},
		{
			name:      "unknown flag returns error",
			args:      []string{"-unknown-flag"},
			lookupEnv: mapLookup(nil),
			wantErr:   true,
		},
		{
			name:      "help flag returns flag.ErrHelp",
			args:      []string{"-h"},
			lookupEnv: mapLookup(nil),
			wantErrIs: flag.ErrHelp,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := config.Load(tc.args, tc.lookupEnv)
			if tc.wantErr || tc.wantErrIs != nil {
				require.Error(t, err)
				if tc.wantErrIs != nil {
					require.ErrorIs(t, err, tc.wantErrIs)
				}
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLoad_EphemeralJWTSecret(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		lookupEnv config.LookupEnvFunc
	}{
		{
			name:      "missing JWT_SECRET generates ephemeral secret",
			lookupEnv: mapLookup(nil),
		},
		{
			name:      "nil lookupEnv generates ephemeral secret",
			lookupEnv: nil,
		},
		{
			name: "whitespace JWT_SECRET generates ephemeral secret",
			lookupEnv: mapLookup(map[string]string{
				"JWT_SECRET": "   ",
			}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg1, err := config.Load([]string{"-d", "postgres://db"}, tc.lookupEnv)
			require.NoError(t, err)
			assert.True(t, cfg1.JWTSecretEphemeral)
			assert.Len(t, cfg1.JWTSecret, 64)

			cfg2, err := config.Load([]string{"-d", "postgres://db"}, tc.lookupEnv)
			require.NoError(t, err)
			assert.True(t, cfg2.JWTSecretEphemeral)
			assert.NotEqual(t, cfg1.JWTSecret, cfg2.JWTSecret)
		})
	}
}

func TestConfig_Validate(t *testing.T) {
	t.Parallel()

	base := config.Config{
		RunAddress:          ":8080",
		DatabaseURI:         "postgres://db",
		JWTSecret:           "secret",
		TokenTTL:            time.Hour,
		AccrualPollInterval: time.Second,
		AccrualWorkers:      1,
	}

	emptySecret := base
	emptySecret.JWTSecret = ""
	require.ErrorIs(t, emptySecret.Validate(), config.ErrEmptyJWTSecret)

	whitespaceSecret := base
	whitespaceSecret.JWTSecret = "   "
	require.ErrorIs(t, whitespaceSecret.Validate(), config.ErrEmptyJWTSecret)

	ephemeralInSecureMode := base
	ephemeralInSecureMode.CookieSecure = true
	ephemeralInSecureMode.JWTSecretEphemeral = true
	require.ErrorIs(t, ephemeralInSecureMode.Validate(), config.ErrEmptyJWTSecret)
}

func TestLoad_HelpPrintsUsageToStderr(t *testing.T) {
	origStderr := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer func() {
		os.Stderr = origStderr
		_ = r.Close()
	}()

	os.Stderr = w
	_, loadErr := config.Load([]string{"-h"}, mapLookup(nil))
	require.NoError(t, w.Close())
	os.Stderr = origStderr

	output, readErr := io.ReadAll(r)
	require.NoError(t, readErr)

	require.ErrorIs(t, loadErr, flag.ErrHelp)
	assert.Contains(t, string(output), "Usage of gophermart:")
	assert.Contains(t, string(output), "-a")
	assert.Contains(t, string(output), "-d")
	assert.Contains(t, string(output), "-r")
}
