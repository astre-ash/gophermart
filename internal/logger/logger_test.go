package logger_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/logger"
)

func TestNew(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		level        string
		wantInfoOut  bool
		wantDebugOut bool
		wantErrIs    error
	}{
		{
			name:         "empty defaults to info",
			level:        "",
			wantInfoOut:  true,
			wantDebugOut: false,
		},
		{
			name:         "debug level logs debug and info",
			level:        "debug",
			wantInfoOut:  true,
			wantDebugOut: true,
		},
		{
			name:         "case insensitive warn hides info",
			level:        "WARN",
			wantInfoOut:  false,
			wantDebugOut: false,
		},
		{
			name:         "error level hides info",
			level:        "error",
			wantInfoOut:  false,
			wantDebugOut: false,
		},
		{
			name:      "unsupported level returns ErrInvalidLevel",
			level:     "trace",
			wantErrIs: logger.ErrInvalidLevel,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			log, err := logger.New(tc.level, &buf)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				assert.Nil(t, log)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, log)

			log.Debug("debug-msg")
			log.Info("info-msg")

			output := buf.String()
			assert.Equal(t, tc.wantDebugOut, bytes.Contains([]byte(output), []byte("debug-msg")))
			assert.Equal(t, tc.wantInfoOut, bytes.Contains([]byte(output), []byte("info-msg")))
		})
	}
}

func TestNew_NilWriter(t *testing.T) {
	t.Parallel()

	log, err := logger.New("info", nil)
	require.NoError(t, err)
	require.NotNil(t, log)

	assert.NotPanics(t, func() {
		log.Info("discarded message")
	})
}
