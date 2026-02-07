package migrunner

import (
	"context"
	"testing"

	"github.com/aak1247/gversions"
	"gorm.io/gorm"
)

func TestRegistry_AutoMigrate_AutoMigratesRegisteredModels(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type A struct {
		ID int `gorm:"primaryKey"`
	}

	reg := NewRegistry()
	if err := reg.RegisterAutoMigrate(&A{}); err != nil {
		t.Fatalf("register automigrate: %v", err)
	}
	if err := reg.RegisterMigration(FuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
		return nil
	}, nil)); err != nil {
		t.Fatalf("register migration: %v", err)
	}

	if err := reg.AutoMigrate(ctx, db, "v0.0.1"); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if !db.Migrator().HasTable(&A{}) {
		t.Fatalf("expected table for A (auto-migrate enabled by default)")
	}
}

func TestRegistry_AutoMigrate_CanDisableSchemaAutoMigrate(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type A struct {
		ID int `gorm:"primaryKey"`
	}

	reg := NewRegistry()
	if err := reg.RegisterAutoMigrate(&A{}); err != nil {
		t.Fatalf("register automigrate: %v", err)
	}
	if err := reg.RegisterMigration(FuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
		return nil
	}, nil)); err != nil {
		t.Fatalf("register migration: %v", err)
	}

	if err := reg.AutoMigrate(ctx, db, "v0.0.1", WithSchemaAutoMigrate(false)); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if db.Migrator().HasTable(&A{}) {
		t.Fatalf("did not expect table for A (auto-migrate disabled)")
	}
}

func TestRegistry_AutoMigrate_OnlyRunsSchemaAutoMigrateWhenUpgrading(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type A struct {
		ID int `gorm:"primaryKey"`
	}

	reg := NewRegistry()
	if err := reg.RegisterAutoMigrate(&A{}); err != nil {
		t.Fatalf("register automigrate: %v", err)
	}

	// current=0.0.0, target=0.0.0 => should be a no-op (no schema auto-migrate)
	if err := reg.AutoMigrate(ctx, db, "0.0.0"); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if db.Migrator().HasTable(&A{}) {
		t.Fatalf("did not expect table for A (not upgrading)")
	}
}

func TestRegistry_AutoMigrate_DoesNotSchemaAutoMigrateWhenAlreadyAtTarget(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type A struct {
		ID int `gorm:"primaryKey"`
	}

	reg := NewRegistry()
	if err := reg.RegisterVersion("v0.0.1"); err != nil {
		t.Fatalf("register version: %v", err)
	}
	if err := reg.AutoMigrate(ctx, db, "v0.0.1"); err != nil {
		t.Fatalf("automigrate #1: %v", err)
	}

	// Register a new model after reaching target. A second call to the same target should be a no-op.
	if err := reg.RegisterAutoMigrate(&A{}); err != nil {
		t.Fatalf("register automigrate: %v", err)
	}
	if err := reg.AutoMigrate(ctx, db, "v0.0.1"); err != nil {
		t.Fatalf("automigrate #2: %v", err)
	}
	if db.Migrator().HasTable(&A{}) {
		t.Fatalf("did not expect table for A (already at target)")
	}
}

func TestRegistry_Upgrade_UsesLatestVersion(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	var applied []string
	reg := NewRegistry()
	if err := reg.RegisterMigrations(
		FuncMigration("v0.0.2", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "v0.0.2")
			return nil
		}, nil),
		FuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "v0.0.1")
			return nil
		}, nil),
	); err != nil {
		t.Fatalf("register: %v", err)
	}

	if err := reg.AutoMigrateLatest(ctx, db); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if got, want := len(applied), 2; got != want {
		t.Fatalf("applied=%v want 2", applied)
	}
	if applied[0] != "v0.0.1" || applied[1] != "v0.0.2" {
		t.Fatalf("order=%v want=[v0.0.1 v0.0.2]", applied)
	}
}

func TestRegistry_Hooks(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type A struct {
		ID int `gorm:"primaryKey"`
	}
	type B struct {
		ID int `gorm:"primaryKey"`
	}

	reg := NewRegistry()
	if err := reg.RegisterAutoMigrate(&A{}, &B{}); err != nil {
		t.Fatalf("register automigrate: %v", err)
	}
	if err := reg.RegisterVersion("v0.0.1"); err != nil {
		t.Fatalf("register version: %v", err)
	}

	var beforeAll, afterAll int
	var afterModel int
	hooks := Hooks{
		BeforeAllMigrate: func(ctx context.Context, db *gorm.DB) error {
			beforeAll++
			return nil
		},
		AfterModelMigrate: func(ctx context.Context, db *gorm.DB, model any) error {
			afterModel++
			return nil
		},
		AfterAllMigrate: func(ctx context.Context, db *gorm.DB) error {
			afterAll++
			return nil
		},
	}

	if err := reg.AutoMigrate(ctx, db, "v0.0.1", WithHooks(hooks)); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	if beforeAll != 1 {
		t.Fatalf("beforeAll=%d want=1", beforeAll)
	}
	if afterAll != 1 {
		t.Fatalf("afterAll=%d want=1", afterAll)
	}
	if afterModel != 2 {
		t.Fatalf("afterModel=%d want=2", afterModel)
	}
}

func TestRegistry_AutoMigrate_UsesCustomVersionComparator(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	var applied []string
	reg := NewRegistry()
	if err := reg.RegisterMigrations(
		FuncMigration("v0.0.2", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "v0.0.2")
			return nil
		}, nil),
		FuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
			applied = append(applied, "v0.0.1")
			return nil
		}, nil),
	); err != nil {
		t.Fatalf("register: %v", err)
	}

	var compareCalls int
	compare := func(a, b string) int {
		compareCalls++
		return gversions.Compare(a, b)
	}

	if err := reg.AutoMigrate(ctx, db, "v0.0.2", WithVersionCompare(compare)); err != nil {
		t.Fatalf("automigrate: %v", err)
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
