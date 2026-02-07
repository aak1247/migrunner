package migrunner

import (
	"context"
	"testing"
)

func TestModelRegistry_AutoMigrate(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	type A struct {
		ID string `gorm:"primaryKey"`
	}
	type B struct {
		ID int `gorm:"primaryKey"`
	}

	reg := NewModelRegistry()
	if err := reg.Register(&A{}, &B{}); err != nil {
		t.Fatalf("register: %v", err)
	}

	if err := reg.AutoMigrate(ctx, db); err != nil {
		t.Fatalf("automigrate: %v", err)
	}

	if !db.Migrator().HasTable(&A{}) {
		t.Fatalf("expected table for A")
	}
	if !db.Migrator().HasTable(&B{}) {
		t.Fatalf("expected table for B")
	}
}

func TestModelRegistry_RegisterRejectsNonStruct(t *testing.T) {
	reg := NewModelRegistry()
	if err := reg.Register(123); err == nil {
		t.Fatalf("expected error")
	}
}

func TestModelRegistry_DedupesByStructType(t *testing.T) {
	reg := NewModelRegistry()

	type A struct{ ID int }
	if err := reg.Register(&A{}, &A{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	models := reg.Models()
	if len(models) != 1 {
		t.Fatalf("models=%d want=1", len(models))
	}
}
