package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"nightwatch/internal/config"
	"nightwatch/internal/event"
	"nightwatch/internal/httpapi"
)

// bootstrapDecider validates payloads during Step 1 before the session manager is wired in Step 2.
type bootstrapDecider struct{}

func (bootstrapDecider) Decide(raw []byte) (int, []byte) {
	ev, verr := event.ParseAndValidate(raw)
	if verr != nil {
		return verr.Status, httpapi.MarshalError(verr.Code)
	}
	if ev.Type != event.TypeSessionStart {
		return http.StatusBadRequest, httpapi.MarshalError(event.ErrUnknownSession)
	}
	return http.StatusOK, []byte(`{"decision":"ACK","reason_codes":["NONE"],"matched_rules":[],"actions":[]}`)
}

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		os.Exit(1)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	}))
	slog.SetDefault(logger)

	handler := httpapi.NewHandler(bootstrapDecider{}, logger)

	addr := fmt.Sprintf("0.0.0.0:%d", cfg.Port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("nightwatch listening", "addr", addr, "config", cfg)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	case <-ctx.Done():
		logger.Info("shutting down gracefully")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
	}
}
