package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/eth"
	"github.com/troycurtisjr/cascade-give/internal/server"
)

const defaultBesuRPCURL = "http://localhost:8545"

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, logger); err != nil {
		logger.Error("service exited with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	rpcURL := os.Getenv("BESU_RPC_URL")
	if rpcURL == "" {
		rpcURL = defaultBesuRPCURL
	}

	mnemonic := os.Getenv("DEV_MNEMONIC")
	if mnemonic == "" {
		mnemonic = eth.DefaultDevMnemonic
	}

	accountCount := eth.DefaultDevAccountCount
	if rawCount := os.Getenv("DEV_ACCOUNT_COUNT"); rawCount != "" {
		parsed, err := strconv.Atoi(rawCount)
		if err != nil || parsed <= 0 {
			return fmt.Errorf("invalid DEV_ACCOUNT_COUNT %q: must be a positive integer", rawCount)
		}
		accountCount = parsed
	}

	keyStore, err := eth.NewKeyStoreFromMnemonic(mnemonic, accountCount)
	if err != nil {
		return fmt.Errorf("initialize keystore: %w", err)
	}

	rpcClient, err := rpc.DialContext(ctx, rpcURL)
	if err != nil {
		return fmt.Errorf("connect to Besu RPC (%s): %w", rpcURL, err)
	}
	defer rpcClient.Close()

	ethService := eth.NewService(rpcClient, keyStore, eth.WithLogger(logger))

	srv := server.New(logger, ethService, server.WithCampaignManager(ethService))
	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting HTTP server", "addr", httpServer.Addr, "besu_rpc_url", rpcURL)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("listen and serve: %w", err)
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutting down HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		return nil
	}
}
