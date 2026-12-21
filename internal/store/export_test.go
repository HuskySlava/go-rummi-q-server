package store

import "github.com/redis/go-redis/v9"

// NewRedisWithPrefix lets tests keep their keys apart from real data.
func NewRedisWithPrefix(client *redis.Client, prefix string) *Redis {
	return &Redis{client: client, prefix: prefix}
}
