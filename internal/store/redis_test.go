package store_test

import (
	"context"
	"crypto/rand"
	"testing"

	"github.com/redis/go-redis/v9"

	"go-rummi-q-server/internal/store"
	"go-rummi-q-server/internal/store/storetest"
)

func TestRedis(t *testing.T) {
	client := realRedis(t)
	storetest.Run(t, func(t *testing.T) store.Store {
		return store.NewRedisWithPrefix(client, newPrefix(t, client))
	})
}

// newPrefix returns a prefix for the keys of one test, and deletes them at its end.
func newPrefix(t *testing.T, client *redis.Client) string {
	t.Helper()
	prefix := "rqtest:" + rand.Text() + ":"
	t.Cleanup(func() { deletePrefix(t, client, prefix) })
	return prefix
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
