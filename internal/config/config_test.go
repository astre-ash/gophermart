package config_test

import (
	"flag"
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
			name:      "defaults with required database URI via flag",
			args:      []string{"-d", "postgres://user:pass@localhost:5432/gophermart"},
			lookupEnv: mapLookup(nil),
			want: config.Config{
				RunAddress:           ":8080",
				DatabaseURI:          "postgres://user:pass@localhost:5432/gophermart",
				AccrualSystemAddress: "",
				LogLevel:             "info",
				JWTSecret:            "gophermart-dev-secret-change-in-prod",
				TokenTTL:             24 * time.Hour,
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
			lookupEnv: nil,
			want: config.Config{
				RunAddress:           "127.0.0.1:9090",
				DatabaseURI:          "postgres://localhost:5432/db",
				AccrualSystemAddress: "http://localhost:8081",
				LogLevel:             "info",
				JWTSecret:            "gophermart-dev-secret-change-in-prod",
				TokenTTL:             24 * time.Hour,
				AccrualPollInterval:  1 * time.Second,
				AccrualWorkers:       5,
			},
		},
		{
			name: "env overrides flags",
			args: []string{
				"-a", ":9000",
				"-d", "postgres://flag-db",
				"-r", "http://flag-accrual:8080",
			},
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS":            ":7070",
				"DATABASE_URI":           "postgres://env-db",
				"ACCRUAL_SYSTEM_ADDRESS": "https://accrual.internal/",
				"LOG_LEVEL":              "DEBUG",
				"JWT_SECRET":             "super-secret-key",
				"TOKEN_TTL":              "2h",
				"ACCRUAL_POLL_INTERVAL":  "500ms",
				"ACCRUAL_WORKERS":        "8",
			}),
			want: config.Config{
				RunAddress:           ":7070",
				DatabaseURI:          "postgres://env-db",
				AccrualSystemAddress: "https://accrual.internal",
				LogLevel:             "debug",
				JWTSecret:            "super-secret-key",
				TokenTTL:             2 * time.Hour,
				AccrualPollInterval:  500 * time.Millisecond,
				AccrualWorkers:       8,
			},
		},
		{
			name: "whitespace env does not override valid flag",
			args: []string{"-a", ":9000", "-d", "postgres://flag-db"},
			lookupEnv: mapLookup(map[string]string{
				"RUN_ADDRESS": "   ",
			}),
			want: config.Config{
				RunAddress:          ":9000",
				DatabaseURI:         "postgres://flag-db",
				LogLevel:            "info",
				JWTSecret:           "gophermart-dev-secret-change-in-prod",
				TokenTTL:            24 * time.Hour,
				AccrualPollInterval: 1 * time.Second,
				AccrualWorkers:      5,
			},
		},
		{
			name:      "missing database URI returns ErrEmptyDatabaseURI",
			args:      nil,
			lookupEnv: mapLookup(nil),
			wantErrIs: config.ErrEmptyDatabaseURI,
		},
		{
			name:      "empty run address via flag returns ErrEmptyRunAddress",
			args:      []string{"-a", "", "-d", "postgres://db"},
			lookupEnv: mapLookup(nil),
			wantErrIs: config.ErrEmptyRunAddress,
		},
		{
			name:      "invalid accrual URL without scheme returns ErrInvalidAccrualURL",
			args:      []string{"-d", "postgres://db", "-r", "not-a-url"},
			lookupEnv: mapLookup(nil),
			wantErrIs: config.ErrInvalidAccrualURL,
		},
		{
			name:      "invalid accrual URL scheme returns ErrInvalidAccrualURL",
			args:      []string{"-d", "postgres://db", "-r", "ftp://localhost:8081"},
			lookupEnv: mapLookup(nil),
			wantErrIs: config.ErrInvalidAccrualURL,
		},
		{
			name:      "invalid accrual URL missing host returns ErrInvalidAccrualURL",
			args:      []string{"-d", "postgres://db", "-r", "http://"},
			lookupEnv: mapLookup(nil),
			wantErrIs: config.ErrInvalidAccrualURL,
		},
		{
			name: "invalid token TTL format returns ErrInvalidTokenTTL",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"TOKEN_TTL": "not-a-duration",
			}),
			wantErrIs: config.ErrInvalidTokenTTL,
		},
		{
			name: "non-positive token TTL returns ErrInvalidTokenTTL",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"TOKEN_TTL": "-5m",
			}),
			wantErrIs: config.ErrInvalidTokenTTL,
		},
		{
			name: "invalid worker count returns ErrInvalidWorkerConfig",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
				"ACCRUAL_WORKERS": "0",
			}),
			wantErrIs: config.ErrInvalidWorkerConfig,
		},
		{
			name: "invalid poll interval returns ErrInvalidWorkerConfig",
			args: []string{"-d", "postgres://db"},
			lookupEnv: mapLookup(map[string]string{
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
