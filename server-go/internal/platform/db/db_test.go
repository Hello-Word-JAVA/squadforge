package db

import (
	"context"
	"testing"
)

func TestMigrateAll141TablesAndSeedCommunityTemplatesOnSQLite(t *testing.T) {
	store, err := OpenSQLite("file::memory:?cache=shared")
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	if err := store.MigrateAndSeed(ctx); err != nil {
		t.Fatalf("MigrateAndSeed failed: %v", err)
	}

	var tableCount int
	err = store.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`,
	).Scan(&tableCount)
	if err != nil {
		t.Fatalf("count sqlite tables: %v", err)
	}
	if tableCount != 141 {
		t.Fatalf("expected exactly 141 tables from canonical schema, got %d", tableCount)
	}

	var tplCount int
	if err := store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM squad_template WHERE tenant_id IS NULL`).Scan(&tplCount); err != nil {
		t.Fatalf("count squad_template: %v", err)
	}
	if tplCount < 4 {
		t.Fatalf("expected >= 4 community squad templates seeded, got %d", tplCount)
	}

	// Idempotency check: running MigrateAndSeed a second time must succeed without duplicating templates
	if err := store.MigrateAndSeed(ctx); err != nil {
		t.Fatalf("second MigrateAndSeed failed: %v", err)
	}
	var tplCount2 int
	_ = store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM squad_template WHERE tenant_id IS NULL`).Scan(&tplCount2)
	if tplCount2 != tplCount {
		t.Fatalf("expected idempotent template count %d, got %d", tplCount, tplCount2)
	}
}
