package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"

	"diplo/internal/config"
	"diplo/internal/plugin"
	"diplo/internal/proxy"
	"diplo/internal/router"
	"diplo/internal/server"
)

type App struct {
	server  *server.Server
	handler *server.Handler

	configPath string
	registry   *plugin.Registry
	logger     *slog.Logger

	configHash [32]byte

	reloadInterval time.Duration

	pluginsMu sync.Mutex
	plugins   []plugin.Plugin
}

type closeablePlugin interface {
	Close() error
}

func New(configPath string, registry *plugin.Registry, logger *slog.Logger) (*App, error) {
	if registry == nil {
		return nil, fmt.Errorf("plugin registry is nil")
	}

	if logger == nil {
		logger = slog.Default()
	}

	cfg, err := config.Load(configPath)
	if err != nil {
		return nil, err
	}

	if err := cfg.ValidatePlugins(registry.KnownPlugins()); err != nil {
		return nil, fmt.Errorf("validate plugins: %w", err)
	}

	routes, plugins, err := buildRoutes(cfg, registry, logger)
	if err != nil {
		return nil, err
	}

	rt := router.New(routes)

	httpProxy := proxy.New(time.Duration(cfg.Server.WriteTimeoutSeconds) * time.Second)

	handler := server.NewHandler(rt, httpProxy, logger)

	reloadInterval := time.Duration(cfg.Server.ConfigReloadIntervalSeconds) * time.Second

	srv := server.New(
		cfg.Server.Address,
		time.Duration(cfg.Server.ReadTimeoutSeconds)*time.Second,
		time.Duration(cfg.Server.WriteTimeoutSeconds)*time.Second,
		time.Duration(cfg.Server.IdleTimeoutSeconds)*time.Second,
		handler,
	)

	hash, err := fileHash(configPath)
	if err != nil {
		return nil, err
	}

	return &App{
		server:         srv,
		handler:        handler,
		configPath:     configPath,
		registry:       registry,
		logger:         logger,
		configHash:     hash,
		reloadInterval: reloadInterval,
		plugins:        plugins,
	}, nil
}

func (a *App) Run() error {
	return a.server.Run()
}

func (a *App) Shutdown(ctx context.Context) error {
	serverErr := a.server.Shutdown(ctx)
	closeErr := a.closePlugins()

	if serverErr != nil && closeErr != nil {
		return fmt.Errorf("shutdown server: %w; close plugins: %v", serverErr, closeErr)
	}

	if serverErr != nil {
		return serverErr
	}

	return closeErr
}

func (a *App) WatchConfig(ctx context.Context) {
	if a.reloadInterval <= 0 {
		return
	}

	ticker := time.NewTicker(a.reloadInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return

		case <-ticker.C:
			currentHash, err := fileHash(a.configPath)
			if err != nil {
				a.logger.Error("check config hash failed", "error", err)
				continue
			}

			if currentHash == a.configHash {
				continue
			}

			if err := a.Reload(); err != nil {
				a.logger.Error("reload config failed", "error", err)
				continue
			}

			a.configHash = currentHash
			a.logger.Info("config reloaded")
		}
	}
}

func (a *App) Reload() error {
	cfg, err := config.Load(a.configPath)
	if err != nil {
		return err
	}

	if err := cfg.ValidatePlugins(a.registry.KnownPlugins()); err != nil {
		return fmt.Errorf("validate plugins: %w", err)
	}

	routes, newPlugins, err := buildRoutes(cfg, a.registry, a.logger)
	if err != nil {
		return err
	}

	newRouter := router.New(routes)

	a.handler.ReplaceRouter(newRouter)

	a.pluginsMu.Lock()
	oldPlugins := a.plugins
	a.plugins = newPlugins
	a.pluginsMu.Unlock()

	if err := closePlugins(oldPlugins); err != nil {
		a.logger.Error("close old plugins failed", "error", err)
	}

	return nil
}

func (a *App) closePlugins() error {
	a.pluginsMu.Lock()
	plugins := a.plugins
	a.plugins = nil
	a.pluginsMu.Unlock()

	return closePlugins(plugins)
}

func closePlugins(plugins []plugin.Plugin) error {
	var result error

	for _, instance := range plugins {
		closeable, ok := instance.(closeablePlugin)
		if !ok {
			continue
		}

		if err := closeable.Close(); err != nil {
			if result == nil {
				result = err
			} else {
				result = fmt.Errorf("%v; %w", result, err)
			}
		}
	}

	return result
}

func fileHash(path string) ([32]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return [32]byte{}, fmt.Errorf("read config for hash: %w", err)
	}

	return sha256.Sum256(data), nil
}

func buildRoutes(cfg *config.Config, registry *plugin.Registry, logger *slog.Logger) ([]router.Route, []plugin.Plugin, error) {
	routes := make([]router.Route, 0, len(cfg.Routes))
	allPlugins := make([]plugin.Plugin, 0)

	for _, routeCfg := range cfg.Routes {
		routePlugins, err := buildRoutePlugins(cfg, registry, routeCfg)
		if err != nil {
			return nil, nil, fmt.Errorf("build plugins for route %q: %w", routeCfg.Name, err)
		}

		route, err := router.NewRoute(routeCfg, routePlugins, logger)
		if err != nil {
			return nil, nil, err
		}

		routes = append(routes, route)
		allPlugins = append(allPlugins, routePlugins...)
	}

	return routes, allPlugins, nil
}

func buildRoutePlugins(
	cfg *config.Config,
	registry *plugin.Registry,
	routeCfg config.RouteConfig,
) ([]plugin.Plugin, error) {
	plugins := make([]plugin.Plugin, 0, len(routeCfg.Plugins))

	for _, pluginRef := range routeCfg.Plugins {
		pluginConfig := cfg.PluginConfig(pluginRef)

		instance, err := registry.Create(pluginRef.Name, pluginConfig)
		if err != nil {
			return nil, err
		}

		plugins = append(plugins, instance)
	}

	return plugins, nil
}

func (a *App) Handler() *server.Handler {
	return a.handler
}
