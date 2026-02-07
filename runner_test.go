package migrunner

import (
	"context"
	"fmt"
	"testing"

	"github.com/aak1247/gversions"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	// Use a unique in-memory database per test to avoid cross-test interference.
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	return db
}

func TestRunner_AppliesInOrder_AndRecordsVersions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type marker struct {
		ID int `gorm:"primaryKey"`
	}

	var applied []string
	migrations := []Migration{
		FuncMigration("0.0.2", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "0.0.2")
			return tx.WithContext(ctx).AutoMigrate(&marker{})
		}, nil),
		FuncMigration("0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "0.0.1")
			return nil
		}, nil),
		FuncMigration("0.0.3", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "0.0.3")
			return nil
		}, nil),
	}

	r, err := NewRunner(RunnerConfig{TargetVersion: "0.0.3"})
	if err != nil {
		t.Fatalf("new runner: %v", err)
	}
	if err := r.Migrate(ctx, db, migrations); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	if got, want := len(applied), 3; got != want {
		t.Fatalf("applied count=%d want=%d (applied=%v)", got, want, applied)
	}
	if applied[0] != "0.0.1" || applied[1] != "0.0.2" || applied[2] != "0.0.3" {
		t.Fatalf("order=%v want=[0.0.1 0.0.2 0.0.3]", applied)
	}

	store := NewSchemaMigrationsStore()
	versions, err := store.AppliedVersions(ctx, db)
	if err != nil {
		t.Fatalf("applied versions: %v", err)
	}
	for _, v := range []string{"0.0.1", "0.0.2", "0.0.3"} {
		if !versions[v] {
			t.Fatalf("missing applied version %s", v)
		}
	}
}

func TestRunner_TargetVersionLimitsExecution(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	var applied []string
	migrations := []Migration{
		FuncMigration("0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "0.0.1")
			return nil
		}, nil),
		FuncMigration("0.0.2", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "0.0.2")
			return nil
		}, nil),
	}

	r, _ := NewRunner(RunnerConfig{TargetVersion: "0.0.1"})
	if err := r.Migrate(ctx, db, migrations); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got, want := len(applied), 1; got != want {
		t.Fatalf("applied=%v want one migration", applied)
	}
	if applied[0] != "0.0.1" {
		t.Fatalf("applied=%v want [0.0.1]", applied)
	}
}

func TestRunner_IdempotentSkipsAppliedVersions(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	var appliedCount int
	migrations := []Migration{
		FuncMigration("0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			appliedCount++
			return nil
		}, nil),
	}

	r, _ := NewRunner(RunnerConfig{TargetVersion: "0.0.1"})
	if err := r.Migrate(ctx, db, migrations); err != nil {
		t.Fatalf("migrate #1: %v", err)
	}
	if err := r.Migrate(ctx, db, migrations); err != nil {
		t.Fatalf("migrate #2: %v", err)
	}
	if got, want := appliedCount, 1; got != want {
		t.Fatalf("appliedCount=%d want=%d", got, want)
	}
}

func TestRunner_UsesCustomVersionComparator(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	var applied []string
	migrations := []Migration{
		FuncMigration("v0.0.2", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "v0.0.2")
			return nil
		}, nil),
		FuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "v0.0.1")
			return nil
		}, nil),
	}

	var compareCalls int
	compare := func(a, b string) int {
		compareCalls++
		return gversions.Compare(a, b)
	}

	r, err := NewRunner(RunnerConfig{TargetVersion: "v0.0.2", Compare: compare})
	if err != nil {
		t.Fatalf("new runner: %v", err)
	}
	if err := r.Migrate(ctx, db, migrations); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if compareCalls == 0 {
		t.Fatalf("expected custom comparator to be used")
	}
	if got, want := len(applied), 2; got != want {
		t.Fatalf("applied=%v want 2", applied)
	}
	if applied[0] != "v0.0.1" || applied[1] != "v0.0.2" {
		t.Fatalf("order=%v want=[v0.0.1 v0.0.2]", applied)
	}
}

func TestRunner_FailureRollsBack(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type Item struct {
		ID int `gorm:"primaryKey"`
		V  int
	}
	if err := db.AutoMigrate(&Item{}); err != nil {
		t.Fatalf("migrate item table: %v", err)
	}

	migrations := []Migration{
		FuncMigration("0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			return tx.WithContext(ctx).Create(&Item{V: 1}).Error
		}, nil),
		FuncMigration("0.0.2", func(ctx context.Context, tx *gorm.DB) error {
			return gorm.ErrInvalidTransaction
		}, nil),
	}

	r, _ := NewRunner(RunnerConfig{TargetVersion: "0.0.2"})
	if err := r.Migrate(ctx, db, migrations); err == nil {
		t.Fatalf("expected error")
	}

	var count int64
	if err := db.Model(&Item{}).Count(&count).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if count != 0 {
		t.Fatalf("count=%d want=0 (tx should rollback)", count)
	}

	versions, err := NewSchemaMigrationsStore().AppliedVersions(ctx, db)
	if err != nil {
		t.Fatalf("versions: %v", err)
	}
	if len(versions) != 0 {
		t.Fatalf("schema_migrations should be empty on rollback, got=%v", versions)
	}
}
