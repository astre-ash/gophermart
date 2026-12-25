package app_test

import (
	"context"
	"errors"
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

		defer func() {
			_ = resp.Body.Close()
		}()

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

type stubRunner struct {
	started chan struct{}
	stopped chan struct{}
}

func (r *stubRunner) Run(ctx context.Context) error {
	close(r.started)
	<-ctx.Done()
	close(r.stopped)
	return nil
}

type funcRunner struct {
	run func(ctx context.Context) error
}

func (r funcRunner) Run(ctx context.Context) error {
	return r.run(ctx)
}

func TestApp_Serve_StopsBackgroundRunner(t *testing.T) {
	t.Parallel()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	runner := &stubRunner{
		started: make(chan struct{}),
		stopped: make(chan struct{}),
	}

	ctx, cancel := context.WithCancel(context.Background())
	application := app.New(config.Config{RunAddress: ln.Addr().String()}, nil, nil, runner)

	done := make(chan error, 1)
	go func() {
		done <- application.Serve(ctx, ln)
	}()

	<-runner.started
	cancel()

	select {
	case serveErr := <-done:
		require.NoError(t, serveErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for app.Serve to stop")
	}

	select {
	case <-runner.stopped:
	default:
		t.Fatal("expected background runner to finish before Serve returned")
	}
}

func TestApp_Serve_BackgroundRunnerErrorTriggersGracefulShutdown(t *testing.T) {
	t.Parallel()

	reqStarted := make(chan struct{})
	releaseHandler := make(chan struct{})
	failRunner := make(chan struct{})
	secondStarted := make(chan struct{})
	secondStopped := make(chan struct{})
	errBoom := errors.New("fatal worker error")

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(reqStarted)
		<-releaseHandler
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	failingRunner := funcRunner{
		run: func(ctx context.Context) error {
			<-failRunner
			return errBoom
		},
	}
	healthyRunner := funcRunner{
		run: func(ctx context.Context) error {
			close(secondStarted)
			<-ctx.Done()
			close(secondStopped)
			return nil
		},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application := app.New(config.Config{RunAddress: ln.Addr().String()}, nil, handler, failingRunner, healthyRunner)

	serveErrCh := make(chan error, 1)
	go func() {
		serveErrCh <- application.Serve(ctx, ln)
	}()

	<-secondStarted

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
		defer func() {
			_ = resp.Body.Close()
		}()

		data, readErr := io.ReadAll(resp.Body)
		respCh <- respResult{status: resp.StatusCode, body: string(data), err: readErr}
	}()

	<-reqStarted
	close(failRunner)

	select {
	case <-secondStopped:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for healthy runner to be canceled")
	}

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
		require.ErrorIs(t, serveErr, errBoom)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for app.Serve to exit")
	}
}

func TestApp_Serve_IgnoresContextCanceledOnShutdown(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	runner := funcRunner{
		run: func(ctx context.Context) error {
			close(started)
			<-ctx.Done()
			return context.Canceled
		},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application := app.New(config.Config{RunAddress: ln.Addr().String()}, nil, nil, runner)

	done := make(chan error, 1)
	go func() {
		done <- application.Serve(ctx, ln)
	}()

	<-started
	cancel()

	select {
	case serveErr := <-done:
		require.NoError(t, serveErr)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for app.Serve to stop")
	}
}

func TestApp_Serve_UnexpectedContextCanceledStopsApp(t *testing.T) {
	t.Parallel()

	runner := funcRunner{
		run: func(ctx context.Context) error {
			return context.Canceled
		},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	application := app.New(config.Config{RunAddress: ln.Addr().String()}, nil, nil, runner)

	done := make(chan error, 1)
	go func() {
		done <- application.Serve(ctx, ln)
	}()

	select {
	case serveErr := <-done:
		require.ErrorIs(t, serveErr, context.Canceled)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for app.Serve to stop")
	}
}
