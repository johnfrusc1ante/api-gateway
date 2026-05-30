package config

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	MatchExact  = "exact"
	MatchPrefix = "prefix"

	BalancingRoundRobin         = "round_robin"
	BalancingRandom             = "random"
	BalancingWeightedRoundRobin = "weighted_round_robin"
	BalancingWeightedRandom     = "weighted_random"
	BalancingIPHash             = "ip_hash"
)

type Config struct {
	Server ServerConfig  `yaml:"server"`
	Routes []RouteConfig `yaml:"routes"`

	Plugins map[string]map[string]any `yaml:"plugins"`
}

type ServerConfig struct {
	Address                     string `yaml:"address"`
	ReadTimeoutSeconds          int    `yaml:"read_timeout_seconds"`
	WriteTimeoutSeconds         int    `yaml:"write_timeout_seconds"`
	IdleTimeoutSeconds          int    `yaml:"idle_timeout_seconds"`
	ConfigReloadIntervalSeconds int    `yaml:"config_reload_interval_seconds"`
}

type RouteConfig struct {
	Name      string           `yaml:"name"`
	Path      string           `yaml:"path"`
	MatchType string           `yaml:"match_type"`
	Methods   []string         `yaml:"methods"`
	Upstreams []UpstreamConfig `yaml:"upstreams"`
	Balancing BalancingConfig  `yaml:"balancing"`
	Plugins   []RoutePluginRef `yaml:"plugins"`
}

type UpstreamConfig struct {
	URL    string `yaml:"url"`
	Weight int    `yaml:"weight"`
}

type BalancingConfig struct {
	Strategy              string `yaml:"strategy"`
	HealthThreshold       int    `yaml:"health_threshold"`
	HealthCooldownSeconds int    `yaml:"health_cooldown_seconds"`
}

type RoutePluginRef struct {
	Name   string         `yaml:"name"`
	Config map[string]any `yaml:"config"`
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}

	var cfg Config

	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.setDefaults()

	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate config: %w", err)
	}

	return &cfg, nil
}

func (c *Config) setDefaults() {
	if c.Server.Address == "" {
		c.Server.Address = ":8080"
	}

	if c.Server.ReadTimeoutSeconds == 0 {
		c.Server.ReadTimeoutSeconds = 10
	}

	if c.Server.WriteTimeoutSeconds == 0 {
		c.Server.WriteTimeoutSeconds = 30
	}

	if c.Server.IdleTimeoutSeconds == 0 {
		c.Server.IdleTimeoutSeconds = 60
	}

	if c.Plugins == nil {
		c.Plugins = make(map[string]map[string]any)
	}

	for i := range c.Routes {
		if c.Routes[i].MatchType == "" {
			c.Routes[i].MatchType = MatchPrefix
		}

		for j := range c.Routes[i].Upstreams {
			if c.Routes[i].Upstreams[j].Weight == 0 {
				c.Routes[i].Upstreams[j].Weight = 1
			}
		}

		if len(c.Routes[i].Upstreams) > 1 && c.Routes[i].Balancing.Strategy == "" {
			c.Routes[i].Balancing.Strategy = BalancingRoundRobin
		}
	}
}

func (c *Config) Validate() error {
	if len(c.Routes) == 0 {
		return fmt.Errorf("routes must not be empty")
	}

	routeNames := make(map[string]int, len(c.Routes))

	for i, route := range c.Routes {
		if err := validateRoute(i, route); err != nil {
			return err
		}

		if previousIndex, exists := routeNames[route.Name]; exists {
			return fmt.Errorf(
				"routes[%d].name %q duplicates routes[%d].name",
				i,
				route.Name,
				previousIndex,
			)
		}

		routeNames[route.Name] = i
	}

	return nil
}

func (c *Config) ValidatePlugins(knownPlugins map[string]struct{}) error {
	for i, route := range c.Routes {
		for j, plugin := range route.Plugins {
			if _, ok := knownPlugins[plugin.Name]; !ok {
				return fmt.Errorf(
					"routes[%d].plugins[%d]: unknown plugin %q",
					i,
					j,
					plugin.Name,
				)
			}
		}
	}

	return nil
}

func (c *Config) PluginConfig(routePlugin RoutePluginRef) map[string]any {
	merged := make(map[string]any)

	if globalConfig, ok := c.Plugins[routePlugin.Name]; ok {
		for key, value := range globalConfig {
			merged[key] = value
		}
	}

	for key, value := range routePlugin.Config {
		merged[key] = value
	}

	return merged
}

func validateRoute(index int, route RouteConfig) error {
	if route.Name == "" {
		return fmt.Errorf("routes[%d].name is required", index)
	}

	if route.Path == "" {
		return fmt.Errorf("routes[%d].path is required", index)
	}

	if !strings.HasPrefix(route.Path, "/") {
		return fmt.Errorf("routes[%d].path must start with /", index)
	}

	if route.MatchType != MatchExact && route.MatchType != MatchPrefix {
		return fmt.Errorf("routes[%d].match_type must be %q or %q", index, MatchExact, MatchPrefix)
	}

	if err := validateMethods(index, route.Methods); err != nil {
		return err
	}

	if err := validateUpstreams(index, route.Upstreams); err != nil {
		return err
	}

	if err := validateBalancing(index, route); err != nil {
		return err
	}

	if err := validateRoutePlugins(index, route.Plugins); err != nil {
		return err
	}

	return nil
}

func validateMethods(routeIndex int, methods []string) error {
	for i, method := range methods {
		method = strings.ToUpper(strings.TrimSpace(method))

		if method == "" {
			return fmt.Errorf("routes[%d].methods[%d] must not be empty", routeIndex, i)
		}

		switch method {
		case http.MethodGet,
			http.MethodHead,
			http.MethodPost,
			http.MethodPut,
			http.MethodPatch,
			http.MethodDelete,
			http.MethodConnect,
			http.MethodOptions,
			http.MethodTrace:
			continue
		default:
			return fmt.Errorf("routes[%d].methods[%d] is unsupported HTTP method: %s", routeIndex, i, method)
		}
	}

	return nil
}

func validateUpstreams(routeIndex int, upstreams []UpstreamConfig) error {
	if len(upstreams) == 0 {
		return fmt.Errorf("routes[%d].upstreams must not be empty", routeIndex)
	}

	for i, upstream := range upstreams {
		if upstream.URL == "" {
			return fmt.Errorf("routes[%d].upstreams[%d].url is required", routeIndex, i)
		}

		if upstream.Weight < 0 {
			return fmt.Errorf("routes[%d].upstreams[%d].weight must not be negative", routeIndex, i)
		}

		parsed, err := url.Parse(upstream.URL)
		if err != nil {
			return fmt.Errorf("routes[%d].upstreams[%d].url is invalid: %w", routeIndex, i, err)
		}

		if parsed.Scheme == "" {
			return fmt.Errorf("routes[%d].upstreams[%d].url must have scheme", routeIndex, i)
		}

		if parsed.Host == "" {
			return fmt.Errorf("routes[%d].upstreams[%d].url must have host", routeIndex, i)
		}

		switch parsed.Scheme {
		case "http", "https", "grpc", "grpcs":
			continue
		default:
			return fmt.Errorf("routes[%d].upstreams[%d].url has unsupported scheme: %s", routeIndex, i, parsed.Scheme)
		}
	}

	return nil
}

func validateBalancing(routeIndex int, route RouteConfig) error {
	strategy := route.Balancing.Strategy

	if strategy == "" {
		return nil
	}

	if len(route.Upstreams) == 1 {
		return fmt.Errorf("routes[%d].balancing is configured but route has only one upstream", routeIndex)
	}

	switch strategy {
	case BalancingRoundRobin,
		BalancingRandom,
		BalancingWeightedRoundRobin,
		BalancingWeightedRandom,
		BalancingIPHash:
		return nil
	default:
		return fmt.Errorf("routes[%d].balancing.strategy is unsupported: %s", routeIndex, strategy)
	}
}

func validateRoutePlugins(routeIndex int, plugins []RoutePluginRef) error {
	for i, plugin := range plugins {
		if plugin.Name == "" {
			return fmt.Errorf("routes[%d].plugins[%d].name is required", routeIndex, i)
		}
	}

	return nil
}
