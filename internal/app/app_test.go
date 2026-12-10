package app_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/astre-ash/gophermart/internal/app"
	"github.com/astre-ash/gophermart/internal/config"
)

func TestApp_Serve_GracefulShutdown(t *testing.T) {
	t.Parallel()

	reqStarted := make(chan struct{})
	releaseHandler := make(chan struct{})

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(reqStarted)
		<-releaseHandler
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application := app.New(config.Config{RunAddress: ln.Addr().String()}, nil, handler)

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- application.Serve(ctx, ln)
	}()

	type respResult struct {
		status int
		body   string
		err    error
	}
	respCh := make(chan respResult, 1)
	go func() {
		client := &http.Client{Timeout: 2 * time.Second}
		resp, reqErr := client.Get("http://" + ln.Addr().String() + "/test")
		if reqErr != nil {
			respCh <- respResult{err: reqErr}
			return
		}
		defer resp.Body.Close()

		data, readErr := io.ReadAll(resp.Body)
		respCh <- respResult{status: resp.StatusCode, body: string(data), err: readErr}
	}()

	<-reqStarted
	cancel()

	close(releaseHandler)

	select {
	case res := <-respCh:
		require.NoError(t, res.err)
		assert.Equal(t, http.StatusOK, res.status)
		assert.Equal(t, "ok", res.body)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight HTTP response")
	}

	select {
	case serveErr := <-serveErrCh:
		require.NoError(t, serveErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for app.Serve to exit")
	}
}
