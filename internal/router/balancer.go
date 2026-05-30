package router

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"diplo/internal/config"
	"diplo/internal/httphelper"
)

type Balancer interface {
	Select(req *http.Request, upstreams []config.UpstreamConfig) (config.UpstreamConfig, error)
}

type RoundRobinBalancer struct {
	mu      sync.Mutex
	current int
}

func (b *RoundRobinBalancer) Select(_ *http.Request, upstreams []config.UpstreamConfig) (config.UpstreamConfig, error) {
	if len(upstreams) == 0 {
		return config.UpstreamConfig{}, fmt.Errorf("upstreams must not be empty")
	}

	if len(upstreams) == 1 {
		return upstreams[0], nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	target := upstreams[b.current%len(upstreams)]
	b.current++

	return target, nil
}

type RandomBalancer struct {
	mu  sync.Mutex
	rnd *rand.Rand
}

func NewRandomBalancer() *RandomBalancer {
	return &RandomBalancer{
		rnd: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (b *RandomBalancer) Select(_ *http.Request, upstreams []config.UpstreamConfig) (config.UpstreamConfig, error) {
	if len(upstreams) == 0 {
		return config.UpstreamConfig{}, fmt.Errorf("upstreams must not be empty")
	}

	if len(upstreams) == 1 {
		return upstreams[0], nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	return upstreams[b.rnd.Intn(len(upstreams))], nil
}

type WeightedRoundRobinBalancer struct {
	mu             sync.Mutex
	currentWeights []int
}

func (b *WeightedRoundRobinBalancer) Select(_ *http.Request, upstreams []config.UpstreamConfig) (config.UpstreamConfig, error) {
	if len(upstreams) == 0 {
		return config.UpstreamConfig{}, fmt.Errorf("upstreams must not be empty")
	}

	if len(upstreams) == 1 {
		return upstreams[0], nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.currentWeights) != len(upstreams) {
		b.currentWeights = make([]int, len(upstreams))
	}

	totalWeight := 0
	bestIndex := 0

	for i, upstream := range upstreams {
		weight := normalizedWeight(upstream.Weight)

		totalWeight += weight
		b.currentWeights[i] += weight

		if b.currentWeights[i] > b.currentWeights[bestIndex] {
			bestIndex = i
		}
	}

	b.currentWeights[bestIndex] -= totalWeight

	return upstreams[bestIndex], nil
}

type WeightedRandomBalancer struct {
	mu  sync.Mutex
	rnd *rand.Rand
}

func NewWeightedRandomBalancer() *WeightedRandomBalancer {
	return &WeightedRandomBalancer{
		rnd: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (b *WeightedRandomBalancer) Select(_ *http.Request, upstreams []config.UpstreamConfig) (config.UpstreamConfig, error) {
	if len(upstreams) == 0 {
		return config.UpstreamConfig{}, fmt.Errorf("upstreams must not be empty")
	}

	if len(upstreams) == 1 {
		return upstreams[0], nil
	}

	totalWeight := 0
	for _, upstream := range upstreams {
		totalWeight += normalizedWeight(upstream.Weight)
	}

	b.mu.Lock()
	randomValue := b.rnd.Intn(totalWeight)
	b.mu.Unlock()

	current := 0
	for _, upstream := range upstreams {
		current += normalizedWeight(upstream.Weight)

		if randomValue < current {
			return upstream, nil
		}
	}

	return upstreams[len(upstreams)-1], nil
}

type IPHashBalancer struct{}

func (b *IPHashBalancer) Select(req *http.Request, upstreams []config.UpstreamConfig) (config.UpstreamConfig, error) {
	if len(upstreams) == 0 {
		return config.UpstreamConfig{}, fmt.Errorf("upstreams must not be empty")
	}

	if len(upstreams) == 1 {
		return upstreams[0], nil
	}

	clientIP := httphelper.ClientIP(req, false)
	hash := fnv.New32a()

	_, _ = hash.Write([]byte(clientIP))

	index := int(hash.Sum32()) % len(upstreams)

	return upstreams[index], nil
}

func NewBalancer(strategy string) (Balancer, error) {
	switch strategy {
	case "", config.BalancingRoundRobin:
		return &RoundRobinBalancer{}, nil

	case config.BalancingRandom:
		return NewRandomBalancer(), nil

	case config.BalancingWeightedRoundRobin:
		return &WeightedRoundRobinBalancer{}, nil

	case config.BalancingWeightedRandom:
		return NewWeightedRandomBalancer(), nil

	case config.BalancingIPHash:
		return &IPHashBalancer{}, nil

	default:
		return nil, fmt.Errorf("unsupported balancing strategy: %s", strategy)
	}
}

func normalizedWeight(weight int) int {
	if weight <= 0 {
		return 1
	}

	return weight
}
