package plugin

import "fmt"

type Factory func(config map[string]any) (Plugin, error)

type Registry struct {
	factories map[string]Factory
}

func NewRegistry() *Registry {
	return &Registry{
		factories: make(map[string]Factory),
	}
}

func (r *Registry) Register(name string, factory Factory) error {
	if name == "" {
		return fmt.Errorf("plugin name is required")
	}

	if factory == nil {
		return fmt.Errorf("plugin factory for %q is nil", name)
	}

	if _, exists := r.factories[name]; exists {
		return fmt.Errorf("plugin %q is already registered", name)
	}

	r.factories[name] = factory
	return nil
}

func (r *Registry) Create(name string, config map[string]any) (Plugin, error) {
	factory, ok := r.factories[name]
	if !ok {
		return nil, fmt.Errorf("unknown plugin: %s", name)
	}

	return factory(config)
}

func (r *Registry) KnownPlugins() map[string]struct{} {
	known := make(map[string]struct{}, len(r.factories))

	for name := range r.factories {
		known[name] = struct{}{}
	}

	return known
}
