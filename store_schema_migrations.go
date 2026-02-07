package migrunner

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type SchemaMigration struct {
	Version   string    `gorm:"column:version;primaryKey;size:128" json:"version"`
	AppliedAt time.Time `gorm:"column:applied_at;not null;index" json:"appliedAt"`
}

func (SchemaMigration) TableName() string { return "schema_migrations" }

type SchemaMigrationsStore struct{}

func NewSchemaMigrationsStore() *SchemaMigrationsStore { return &SchemaMigrationsStore{} }

func (s *SchemaMigrationsStore) Ensure(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("store ensure: nil db")
	}
	return db.WithContext(ctx).AutoMigrate(&SchemaMigration{})
}

func (s *SchemaMigrationsStore) AppliedVersions(ctx context.Context, db *gorm.DB) (map[string]bool, error) {
	if db == nil {
		return nil, fmt.Errorf("store applied: nil db")
	}
	var rows []SchemaMigration
	if err := db.WithContext(ctx).Select("version").Find(&rows).Error; err != nil {
		// Allow "no such table" to be treated as "no versions applied" so AutoMigrate
		// can decide whether an upgrade is needed without forcing schema creation.
		if isMissingTableError(err) {
			return map[string]bool{}, nil
		}
		return nil, err
	}
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		if r.Version == "" {
			continue
		}
		out[r.Version] = true
	}
	return out, nil
}

func isMissingTableError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	// sqlite
	if strings.Contains(msg, "no such table") {
		return true
	}
	// postgres / mysql-ish
	if strings.Contains(msg, "does not exist") {
		return true
	}
	if strings.Contains(msg, "unknown table") {
		return true
	}
	return false
}

func (s *SchemaMigrationsStore) RecordApplied(ctx context.Context, db *gorm.DB, version string) error {
	if db == nil {
		return fmt.Errorf("store record: nil db")
	}
	if version == "" {
		return fmt.Errorf("store record: empty version")
	}
	row := &SchemaMigration{
		Version:   version,
		AppliedAt: time.Now(),
	}
	return db.WithContext(ctx).Create(row).Error
}
