package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"diplo/internal/plugin"
	"diplo/internal/proxy"
	"diplo/internal/router"
)

type Server struct {
	httpServer *http.Server
}

type Handler struct {
	router atomic.Value
	proxy  *proxy.Proxy
	logger *slog.Logger
}

func New(
	address string,
	readTimeout time.Duration,
	writeTimeout time.Duration,
	idleTimeout time.Duration,
	handler http.Handler,
) *Server {
	return &Server{
		httpServer: &http.Server{
			Addr:         address,
			Handler:      handler,
			ReadTimeout:  readTimeout,
			WriteTimeout: writeTimeout,
			IdleTimeout:  idleTimeout,
		},
	}
}

func (s *Server) Run() error {
	err := s.httpServer.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}

	return err
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

func NewHandler(rt *router.Router, httpProxy *proxy.Proxy, logger *slog.Logger) *Handler {
	if logger == nil {
		logger = slog.Default()
	}

	h := &Handler{
		proxy:  httpProxy,
		logger: logger,
	}

	h.ReplaceRouter(rt)

	return h
}

func (h *Handler) ReplaceRouter(rt *router.Router) {
	if rt == nil {
		return
	}

	h.router.Store(rt)
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rt, ok := h.router.Load().(*router.Router)
	if !ok || rt == nil {
		http.Error(w, "router is not initialized", http.StatusInternalServerError)
		return
	}

	match, err := rt.Match(r)
	if err != nil {
		h.handleRouterError(w, err)
		return
	}

	var ctx *plugin.Context
	if requiresResponseBuffer(match.Plugins) {
		ctx = plugin.NewBufferedContext(w, r)
	} else {
		ctx = plugin.NewDirectContext(w, r)
	}

	ctx.Route = plugin.Route{
		Name:         match.RouteName,
		Target:       match.Target,
		ReportResult: match.ReportResult,
	}

	chain := plugin.NewChain(match.Plugins)

	final := func(ctx *plugin.Context) error {
		return h.proxy.Forward(ctx)
	}

	err = chain.Execute(ctx, final)
	if err != nil && !errors.Is(err, plugin.ErrAbort) {
		if !ctx.Response.HeaderWasWritten() {
			_ = ctx.Abort(http.StatusInternalServerError, "internal server error")
		}

		h.logger.Error(
			"request handling failed",
			"route", ctx.Route.Name,
			"method", r.Method,
			"path", r.URL.Path,
			"error", err,
		)
	}

	if err := ctx.Response.Commit(); err != nil {
		h.logger.Error(
			"commit response failed",
			"route", ctx.Route.Name,
			"method", r.Method,
			"path", r.URL.Path,
			"error", err,
		)
	}
}

func requiresResponseBuffer(plugins []plugin.Plugin) bool {
	for _, instance := range plugins {
		required, ok := instance.(plugin.ResponseBufferRequired)
		if ok && required.RequiresResponseBuffer() {
			return true
		}
	}

	return false
}

func (h *Handler) handleRouterError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, router.ErrRouteNotFound):
		http.Error(w, "route not found", http.StatusNotFound)

	case errors.Is(err, router.ErrMethodNotAllowed):
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)

	default:
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}
