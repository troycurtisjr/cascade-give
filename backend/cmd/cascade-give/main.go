// Command cascade-give is the HTTP + background monitor microservice entrypoint.
// It wires together the application service, database, Ethereum RPC client, and
// chain monitor, then serves the HTTP API with graceful shutdown.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum/rpc"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/troycurtisjr/cascade-give/internal/app"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/db"
	"github.com/troycurtisjr/cascade-give/internal/monitor"
	"github.com/troycurtisjr/cascade-give/internal/server"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	databaseURL := getEnv("DATABASE_URL", "postgres://postgres:postgres@localhost:5432/cascade_give?sslmode=disable")
	rpcURL := getEnv("ETH_RPC_URL", "http://localhost:8545")
	listenAddr := getEnv("LISTEN_ADDR", ":8080")
	pollInterval := getEnvDuration("POLL_INTERVAL", 2*time.Second)
	logBatchSize := getEnvUint64("LOG_BATCH_SIZE", 500)

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	logger.Info("starting cascade-give",
		"database_url", databaseURL,
		"rpc_url", rpcURL,
		"listen_addr", listenAddr,
		"poll_interval", pollInterval.String(),
		"log_batch_size", logBatchSize,
	)

	// Connect to Postgres and run embedded migrations.
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		logger.Error("connect database", "err", err)
		os.Exit(1)
	}
	defer pool.Close()

	if err := db.Migrate(ctx, pool); err != nil {
		logger.Error("run migrations", "err", err)
		os.Exit(1)
	}

	// Connect to the Ethereum JSON-RPC endpoint.
	rawClient, err := rpc.DialContext(ctx, rpcURL)
	if err != nil {
		logger.Error("connect ethereum rpc", "err", err)
		os.Exit(1)
	}
	defer rawClient.Close()

	// Wire the application service. The same RPC caller is shared between the
	// eth.Client (service operations) and the monitor.Client (monitor operations).
	codec := contracts.NewCodec()
	store := db.NewPostgresStore(pool)
	svc := app.New(store, codec, rawClient)
	defer svc.Close()

	// Start the chain monitor in a managed goroutine.
	mon := monitor.NewMonitor(store, codec, svc.Chain(), pollInterval, logger)
	go func() {
		if err := mon.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("monitor stopped", "err", err)
		}
	}()

	// Serve the HTTP API.
	handler := server.NewHandler(svc)
	srv := &http.Server{Addr: listenAddr, Handler: handler}
	go func() {
		logger.Info("http server listening", "addr", listenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server stopped", "err", err)
		}
	}()

	// Wait for shutdown signal, then shut down gracefully.
	<-ctx.Done()
	logger.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http server shutdown", "err", err)
	}

	logger.Info("shutdown complete")
}

func getEnv(key, defaultVal string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultVal
}

func getEnvDuration(key string, defaultVal time.Duration) time.Duration {
	v := strings.TrimSpace(getEnv(key, ""))
	if v == "" {
		return defaultVal
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return defaultVal
	}
	return d
}

func getEnvUint64(key string, defaultVal uint64) uint64 {
	v := strings.TrimSpace(getEnv(key, ""))
	if v == "" {
		return defaultVal
	}
	n, err := strconv.ParseUint(v, 10, 64)
	if err != nil {
		return defaultVal
	}
	return n
}
