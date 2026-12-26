package storetest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"testing"

	"github.com/kanadeblisst00/geolook/internal/store"
	"github.com/kanadeblisst00/geolook/internal/store/pg"
)

func OpenTestPG(t *testing.T, dsn string) *pg.Store {
	t.Helper()
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schema := "geolook_test_" + hex.EncodeToString(b)

	admin, err := pg.Open(ctx, dsn, 2)
	if err != nil {
		t.Fatalf("open pg admin: %v", err)
	}
	if _, err := admin.Pool().Exec(ctx, fmt.Sprintf("CREATE SCHEMA %s", schema)); err != nil {
		_ = admin.Close()
		t.Fatalf("create test schema %s: %v", schema, err)
	}
	_ = admin.Close()

	st, err := pg.OpenWithSchema(ctx, dsn, schema, 4)
	if err != nil {
		t.Fatalf("open pg schema %s: %v", schema, err)
	}
	if err := st.Migrate(ctx); err != nil {
		_ = st.Close()
		t.Fatalf("migrate test schema %s: %v", schema, err)
	}

	t.Cleanup(func() {
		_ = st.Close()
		if adm, err := pg.Open(context.Background(), dsn, 1); err == nil {
			_, _ = adm.Pool().Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", schema))
			_ = adm.Close()
		}
	})
	return st
}

// UseTestStore installs an isolated Store for tests (PG schema if TEST_DATABASE_URL is set,
// otherwise an in-memory store), and optionally redirects *string dir vars (e.g. &geolib.Work)
// to t.TempDir().
func UseTestStore(t *testing.T, dirPtrs ...*string) store.Store {
	t.Helper()
	for _, ptr := range dirPtrs {
		if ptr == nil {
			continue
		}
		orig := *ptr
		*ptr = t.TempDir()
		p := ptr
		t.Cleanup(func() { *p = orig })
	}

	var st store.Store
	if dsn := os.Getenv("TEST_DATABASE_URL"); dsn != "" {
		st = OpenTestPG(t, dsn)
	} else {
		st = NewMemStore()
	}
	prev := store.SetDefault(st)
	t.Cleanup(func() {
		store.SetDefault(prev)
		_ = st.Close()
	})
	return st
}
