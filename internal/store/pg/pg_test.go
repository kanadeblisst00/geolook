package pg_test

import (
	"context"
	"os"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/pg"
	"github.com/kanadeblisst00/geolook/internal/store/storetest"
)

func TestOpenRejectsEmptyDSN(t *testing.T) {
	if _, err := pg.Open(context.Background(), "   ", 4); err == nil {
		t.Fatal("expected error for empty DSN")
	}
}

func TestPGContract(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping PostgreSQL integration contract tests")
	}
	storetest.RunContractTests(t, func(t *testing.T) store.Store {
		return storetest.OpenTestPG(t, dsn)
	})
}
