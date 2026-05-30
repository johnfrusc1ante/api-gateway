package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"
	"time"

	"diplo/internal/app"
	"diplo/internal/plugin"
	authPlugin "diplo/plugins/auth"
	cachePlugin "diplo/plugins/cache"
	loggerPlugin "diplo/plugins/logger"
	ratelimitPlugin "diplo/plugins/ratelimiter"
)

func main() {
	configPath := flag.String("config", "./configs/gateway.yaml", "path to gateway config")
	flag.Parse()

	coreLogger, closeLogger, err := newCoreLogger("./logs/gateway.log")
	if err != nil {
		panic(err)
	}
	defer closeLogger()

	registry := plugin.NewRegistry()

	if err := registry.Register(loggerPlugin.Name, loggerPlugin.New); err != nil {
		coreLogger.Error("register logger plugin failed", "error", err)
		os.Exit(1)
	}

	if err := registry.Register(cachePlugin.Name, cachePlugin.New); err != nil {
		coreLogger.Error("register cache plugin failed", "error", err)
		os.Exit(1)
	}

	if err := registry.Register(ratelimitPlugin.Name, ratelimitPlugin.New); err != nil {
		coreLogger.Error("register ratelimit plugin failed", "error", err)
		os.Exit(1)
	}

	if err := registry.Register(authPlugin.Name, authPlugin.New); err != nil {
		coreLogger.Error("register auth plugin failed", "error", err)
		os.Exit(1)
	}

	application, err := app.New(*configPath, registry, coreLogger)
	if err != nil {
		coreLogger.Error("create application failed", "error", err)
		os.Exit(1)
	}

	stopCtx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	go application.WatchConfig(stopCtx)

	runErr := make(chan error, 1)

	go func() {
		runErr <- application.Run()
	}()

	select {
	case err := <-runErr:
		if err != nil {
			coreLogger.Error("server stopped with error", "error", err)
			os.Exit(1)
		}

	case <-stopCtx.Done():
		coreLogger.Info("shutdown signal received")

		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		if err := application.Shutdown(shutdownCtx); err != nil {
			coreLogger.Error("shutdown failed", "error", err)
			os.Exit(1)
		}

		coreLogger.Info("shutdown completed")
	}
}
