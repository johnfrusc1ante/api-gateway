package ratelimit

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

type redisClientKey struct {
	Addr     string
	Password string
	DB       int
}

var sharedRedis = struct {
	mu     sync.Mutex
	client *redis.Client
	key    redisClientKey
	refs   int
}{
	client: nil,
	refs:   0,
}

func acquireRedisClient(config Config) (*redis.Client, error) {
	key := redisClientKey{
		Addr:     config.RedisAddr,
		Password: config.RedisPassword,
		DB:       config.RedisDB,
	}

	sharedRedis.mu.Lock()

	if sharedRedis.client != nil {
		if sharedRedis.key != key {
			sharedRedis.mu.Unlock()
			return nil, fmt.Errorf("redis config differs between ratelimit plugin instances")
		}

		sharedRedis.refs++
		client := sharedRedis.client
		sharedRedis.mu.Unlock()

		return client, nil
	}

	client := redis.NewClient(&redis.Options{
		Addr:     config.RedisAddr,
		Password: config.RedisPassword,
		DB:       config.RedisDB,
	})

	sharedRedis.client = client
	sharedRedis.key = key
	sharedRedis.refs = 1

	sharedRedis.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		sharedRedis.mu.Lock()

		if sharedRedis.client == client {
			sharedRedis.client = nil
			sharedRedis.key = redisClientKey{}
			sharedRedis.refs = 0
		}

		sharedRedis.mu.Unlock()

		_ = client.Close()

		return nil, fmt.Errorf("connect to redis: %w", err)
	}

	return client, nil
}

func releaseRedisClient() error {
	sharedRedis.mu.Lock()

	if sharedRedis.client == nil {
		sharedRedis.mu.Unlock()
		return nil
	}

	sharedRedis.refs--

	if sharedRedis.refs > 0 {
		sharedRedis.mu.Unlock()
		return nil
	}

	client := sharedRedis.client

	sharedRedis.client = nil
	sharedRedis.key = redisClientKey{}
	sharedRedis.refs = 0

	sharedRedis.mu.Unlock()

	return client.Close()
}
