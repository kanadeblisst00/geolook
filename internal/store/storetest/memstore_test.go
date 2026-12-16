package storetest

import (
	"testing"

	"github.com/aigclink/geolook/internal/store"
)

func TestMemStoreContract(t *testing.T) {
	RunContractTests(t, func(t *testing.T) store.Store {
		return NewMemStore()
	})
}
