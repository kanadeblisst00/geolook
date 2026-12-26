package storetest

import (
	"testing"

	"github.com/kanadeblisst00/geolook/internal/store"
)

func TestMemStoreContract(t *testing.T) {
	RunContractTests(t, func(t *testing.T) store.Store {
		return NewMemStore()
	})
}
