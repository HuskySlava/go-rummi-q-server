package store_test

import (
	"testing"

	"go-rummi-q-server/internal/store"
	"go-rummi-q-server/internal/store/storetest"
)

func TestMemory(t *testing.T) {
	storetest.Run(t, func(*testing.T) store.Store { return store.NewMemory() })
}
