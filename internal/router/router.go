package router

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"diplo/internal/config"
	"diplo/internal/plugin"
)

var (
	ErrRouteNotFound    = errors.New("route not found")
	ErrMethodNotAllowed = errors.New("method not allowed")
)

type Match struct {
	RouteName string
	Target    string
	Plugins   []plugin.Plugin
}

type Route struct {
	Name      string
	Path      string
	MatchType string
	Methods   map[string]struct{}
	Upstreams []config.UpstreamConfig
	Balancer  Balancer
	Plugins   []plugin.Plugin
}

type Router struct {
	routes []Route
}

func New(routes []Route) *Router {
	sort.SliceStable(routes, func(i, j int) bool {
		return len(routes[i].Path) > len(routes[j].Path)
	})

	return &Router{
		routes: routes,
	}
}

func NewRoute(
	cfg config.RouteConfig,
	plugins []plugin.Plugin,
) (Route, error) {
	balancer, err := NewBalancer(cfg.Balancing.Strategy)
	if err != nil {
		return Route{}, fmt.Errorf("create balancer for route %q: %w", cfg.Name, err)
	}

	return Route{
		Name:      cfg.Name,
		Path:      normalizePath(cfg.Path),
		MatchType: cfg.MatchType,
		Methods:   buildMethods(cfg.Methods),
		Upstreams: cfg.Upstreams,
		Balancer:  balancer,
		Plugins:   plugins,
	}, nil
}

func (r *Router) Match(req *http.Request) (*Match, error) {
	if req == nil {
		return nil, fmt.Errorf("request is nil")
	}

	path := normalizePath(req.URL.Path)
	method := strings.ToUpper(req.Method)

	for i := range r.routes {
		route := &r.routes[i]

		if !route.matchesPath(path) {
			continue
		}

		if !route.allowsMethod(method) {
			return nil, ErrMethodNotAllowed
		}

		target, err := route.Balancer.Select(req, route.Upstreams)
		if err != nil {
			return nil, fmt.Errorf("select upstream for route %q: %w", route.Name, err)
		}

		return &Match{
			RouteName: route.Name,
			Target:    target.URL,
			Plugins:   route.Plugins,
		}, nil
	}

	return nil, ErrRouteNotFound
}

func (r *Route) matchesPath(path string) bool {
	switch r.MatchType {
	case config.MatchExact:
		return path == r.Path

	case config.MatchPrefix:
		if r.Path == "/" {
			return true
		}

		return path == r.Path || strings.HasPrefix(path, r.Path+"/")

	default:
		return false
	}
}

func (r *Route) allowsMethod(method string) bool {
	if len(r.Methods) == 0 {
		return true
	}

	_, ok := r.Methods[method]
	return ok
}

func buildMethods(methods []string) map[string]struct{} {
	if len(methods) == 0 {
		return nil
	}

	result := make(map[string]struct{}, len(methods))

	for _, method := range methods {
		result[strings.ToUpper(strings.TrimSpace(method))] = struct{}{}
	}

	return result
}

func normalizePath(path string) string {
	if path == "" {
		return "/"
	}

	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}

	if path != "/" {
		path = strings.TrimRight(path, "/")
	}

	return path
}
