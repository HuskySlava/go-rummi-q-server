package store_test

import (
	"context"
	"crypto/rand"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"

	"go-rummi-q-server/internal/store"
	"go-rummi-q-server/internal/store/storetest"
)

func TestRedis(t *testing.T) {
	addr := os.Getenv("RQ_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("RQ_TEST_REDIS_ADDR is not set")
	}

	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("ping redis at %s: %v", addr, err)
	}

	storetest.Run(t, func(t *testing.T) store.Store {
		prefix := "rqtest:" + rand.Text() + ":"
		t.Cleanup(func() { deletePrefix(t, client, prefix) })
		return store.NewRedisWithPrefix(client, prefix)
	})
}

// deletePrefix removes only the keys of one test: the server may hold other data.
func deletePrefix(t *testing.T, client *redis.Client, prefix string) {
	t.Helper()
	// t.Context is already cancelled during cleanup.
	ctx := context.Background()

	var keys []string
	iter := client.Scan(ctx, 0, prefix+"*", 100).Iterator()
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if err := iter.Err(); err != nil {
		t.Errorf("scan test keys: %v", err)
	}
	if len(keys) == 0 {
		return
	}
	if err := client.Del(ctx, keys...).Err(); err != nil {
		t.Errorf("delete test keys: %v", err)
	}
}
