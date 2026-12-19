// Package main is the entry point for the Gophermart loyalty HTTP service.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/crypto/bcrypt"

	"github.com/astre-ash/gophermart/internal/app"
	"github.com/astre-ash/gophermart/internal/auth"
	"github.com/astre-ash/gophermart/internal/config"
	"github.com/astre-ash/gophermart/internal/logger"
	"github.com/astre-ash/gophermart/internal/service"
	"github.com/astre-ash/gophermart/internal/storage/postgres"
	httpapi "github.com/astre-ash/gophermart/internal/transport/http"
	"github.com/astre-ash/gophermart/migrations"
)

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		fmt.Fprintf(os.Stderr, "gophermart: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(os.Args[1:], os.LookupEnv)
	if err != nil {
		return err
	}

	log, err := logger.New(cfg.LogLevel, os.Stdout)
	if err != nil {
		return fmt.Errorf("init logger: %w", err)
	}

	pool, err := postgres.NewPool(ctx, cfg.DatabaseURI)
	if err != nil {
		return fmt.Errorf("connect postgres: %w", err)
	}
	defer pool.Close()

	if err := postgres.Migrate(ctx, pool, migrations.FS); err != nil {
		return fmt.Errorf("run migrations: %w", err)
	}
	log.Info("database connection established and migrations applied")

	userRepo, err := postgres.NewUserRepository(pool)
	if err != nil {
		return fmt.Errorf("init user repository: %w", err)
	}

	orderRepo, err := postgres.NewOrderRepository(pool)
	if err != nil {
		return fmt.Errorf("init order repository: %w", err)
	}

	balanceRepo, err := postgres.NewBalanceRepository(pool)
	if err != nil {
		return fmt.Errorf("init balance repository: %w", err)
	}

	hasher := auth.NewBcryptHasher(bcrypt.DefaultCost)
	jwtManager, err := auth.NewJWTManager(cfg.JWTSecret, cfg.TokenTTL)
	if err != nil {
		return fmt.Errorf("init jwt manager: %w", err)
	}

	authService, err := service.NewAuthService(userRepo, hasher, jwtManager)
	if err != nil {
		return fmt.Errorf("init auth service: %w", err)
	}

	orderService, err := service.NewOrderService(orderRepo)
	if err != nil {
		return fmt.Errorf("init order service: %w", err)
	}

	balanceService, err := service.NewBalanceService(balanceRepo)
	if err != nil {
		return fmt.Errorf("init balance service: %w", err)
	}

	router := httpapi.NewRouter(httpapi.RouterDeps{
		Logger:         log,
		AuthService:    authService,
		OrderService:   orderService,
		BalanceService: balanceService,
		TokenParser:    jwtManager,
	})

	application := app.New(cfg, log, router)
	if err := application.Run(ctx); err != nil {
		log.Error("application stopped with error", slog.Any("error", err))
		return err
	}

	return nil
}
