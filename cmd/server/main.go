package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rahulyadav/vendor-payout/internal/handler"
	"github.com/rahulyadav/vendor-payout/internal/repository"
	"github.com/rahulyadav/vendor-payout/internal/service"
)

func main() {
	probe := flag.Bool("healthcheck", false, "check the local server's readiness and exit")
	flag.Parse()
	addr := os.Getenv("APP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if *probe {
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			os.Exit(1)
		}
		client := http.Client{Timeout: 3 * time.Second}
		response, err := client.Get("http://127.0.0.1:" + port + "/health/ready")
		if err != nil {
			os.Exit(1)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(addr, logger); err != nil {
		logger.Error("server_stopped", "error", err)
		os.Exit(1)
	}
}

func run(addr string, logger *slog.Logger) error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL is required; see .env.example and README.md")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var repo *repository.Postgres
	var err error
	for attempt := 0; attempt < 30; attempt++ {
		attemptCtx, attemptCancel := context.WithTimeout(ctx, 3*time.Second)
		repo, err = repository.Open(attemptCtx, dsn)
		attemptCancel()
		if err == nil {
			break
		}
		if attempt == 29 {
			return fmt.Errorf("database unavailable after startup retries: %w", err)
		}
		logger.Info("waiting_for_database", "attempt", attempt+1)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(time.Second):
		}
	}
	defer repo.Close()
	migrateCtx, migrateCancel := context.WithTimeout(ctx, 20*time.Second)
	err = repo.Migrate(migrateCtx)
	migrateCancel()
	if err != nil {
		return err
	}
	e := handler.New(service.New(repo), logger, os.Getenv("STATIC_DIR"))
	e.Server.ReadHeaderTimeout = 5 * time.Second
	e.Server.ReadTimeout = 30 * time.Second
	e.Server.WriteTimeout = 45 * time.Second
	e.Server.IdleTimeout = 60 * time.Second
	failures := make(chan error, 1)
	go func() { logger.Info("server_listening", "address", addr); failures <- e.Start(addr) }()
	select {
	case err = <-failures:
		if err != http.ErrServerClosed {
			return err
		}
	case <-ctx.Done():
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err = e.Shutdown(shutdownCtx); err != nil {
			return err
		}
	}
	return nil
}
