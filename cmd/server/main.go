package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Mauraza/academic-manager/internal/app"
)

func run() error {
	migrateOnly := flag.Bool("migrate-only", false, "apply migrations and exit")
	flag.Parse()
	config, err := app.LoadConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	store, err := app.OpenStore(startup, config.DatabaseURL)
	if err != nil {
		return err
	}
	defer store.DB.Close()
	if err := store.Migrate(startup); err != nil {
		return err
	}
	if *migrateOnly {
		slog.Info("migrations applied")
		return nil
	}
	application, err := app.New(config, store, slog.Default())
	if err != nil {
		return err
	}
	server := &http.Server{Addr: config.Addr, Handler: application.Handler(),
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second,
		WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 * 1024}
	serveErr := make(chan error, 1)
	go func() {
		slog.Info("server starting", "address", config.Addr, "timezone", config.Location.String())
		serveErr <- server.ListenAndServe()
	}()
	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return err
		}
		err := <-serveErr
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
