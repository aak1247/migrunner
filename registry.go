package migrunner

import (
	"context"
	"fmt"
	"sync"

	"gorm.io/gorm"
)

// Registry is the registration-first API surface of migrunner.
//
// Typical usage:
//   - RegisterAutoMigrate(models...) for schema that should always be kept in sync
//   - RegisterMigration(m) for versioned upgrade steps
//   - AutoMigrate(ctx, db, targetVersion) to apply up to a target
type Registry struct {
	autoMigrate *ModelRegistry
	migrations  *MigrationRegistry
}

func NewRegistry() *Registry {
	return &Registry{
		autoMigrate: NewModelRegistry(),
		migrations:  NewMigrationRegistry(),
	}
}

// Default is the package-level registry used by the top-level Register*/Upgrade* functions.
var Default = NewRegistry()

// RegisterAutoMigrate registers GORM models that should be auto-migrated before running migrations.
func RegisterAutoMigrate(models ...any) error { return Default.RegisterAutoMigrate(models...) }

// RegisterMigration registers a versioned migration.
func RegisterMigration(m Migration) error { return Default.RegisterMigration(m) }

// RegisterMigrations registers multiple versioned migrations.
func RegisterMigrations(migrations ...Migration) error {
	return Default.RegisterMigrations(migrations...)
}

// RegisterVersion registers a no-op migration for a version.
// Useful if you primarily rely on schema auto-migration but still want version gating.
func RegisterVersion(version string) error { return Default.RegisterVersion(version) }

// RegisterFuncMigration is a convenience wrapper around FuncMigration + RegisterMigration.
func RegisterFuncMigration(version string, up func(ctx context.Context, tx *gorm.DB) error, down func(ctx context.Context, tx *gorm.DB) error) error {
	return RegisterMigration(FuncMigration(version, up, down))
}

// AutoMigrate migrates schema (optionally) and applies registered migrations up to (and including) targetVersion.
func AutoMigrate(ctx context.Context, db *gorm.DB, targetVersion string, opts ...Option) error {
	return Default.AutoMigrate(ctx, db, targetVersion, opts...)
}

// AutoMigrateLatest applies up to the latest registered migration version.
// If no migrations are registered, it does nothing.
func AutoMigrateLatest(ctx context.Context, db *gorm.DB, opts ...Option) error {
	return Default.AutoMigrateLatest(ctx, db, opts...)
}

// UpgradeTo is deprecated; use AutoMigrate.
//
// Deprecated: use AutoMigrate(ctx, db, targetVersion, opts...).
func UpgradeTo(ctx context.Context, db *gorm.DB, targetVersion string, opts ...Option) error {
	return AutoMigrate(ctx, db, targetVersion, opts...)
}

// Upgrade is deprecated; use AutoMigrateLatest.
//
// Deprecated: use AutoMigrateLatest(ctx, db, opts...).
func Upgrade(ctx context.Context, db *gorm.DB, opts ...Option) error {
	return AutoMigrateLatest(ctx, db, opts...)
}

func (r *Registry) RegisterAutoMigrate(models ...any) error {
	return r.autoMigrate.Register(models...)
}

func (r *Registry) RegisterMigration(m Migration) error {
	return r.migrations.Register(m)
}

func (r *Registry) RegisterMigrations(migrations ...Migration) error {
	return r.migrations.Register(migrations...)
}

func (r *Registry) RegisterVersion(version string) error {
	return r.RegisterMigration(FuncMigration(version, func(context.Context, *gorm.DB) error { return nil }, nil))
}

func (r *Registry) AutoMigrateModels(ctx context.Context, db *gorm.DB) error {
	if r == nil {
		return fmt.Errorf("automigrate: nil registry")
	}
	return r.autoMigrate.AutoMigrate(ctx, db)
}

func (r *Registry) AutoMigrateLatest(ctx context.Context, db *gorm.DB, opts ...Option) error {
	cfg := options{}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	compare := normalizeCompare(cfg.compare)

	target := r.migrations.LatestVersionWith(compare)
	if target == "" {
		return nil
	}
	return r.AutoMigrate(ctx, db, target, opts...)
}

type options struct {
	store           Store
	lock            Lock
	logger          Logger
	callDownOnError bool
	autoMigrate     bool
	hooks           Hooks
	compare         CompareFunc
}

// Option configures AutoMigrate.
type Option func(*options)

func WithStore(store Store) Option {
	return func(o *options) { o.store = store }
}

func WithLock(lock Lock) Option {
	return func(o *options) { o.lock = lock }
}

func WithLogger(logger Logger) Option {
	return func(o *options) { o.logger = logger }
}

func WithCallDownOnError(enabled bool) Option {
	return func(o *options) { o.callDownOnError = enabled }
}

// WithVersionCompare overrides how migrunner compares version strings.
//
// Default: gversions.Compare.
func WithVersionCompare(compare CompareFunc) Option {
	return func(o *options) { o.compare = compare }
}

// Hooks defines optional lifecycle hooks for AutoMigrate.
// All hooks are best-effort; if a hook returns an error, AutoMigrate stops and returns that error.
type Hooks struct {
	BeforeAllMigrate  func(ctx context.Context, db *gorm.DB) error
	AfterModelMigrate func(ctx context.Context, db *gorm.DB, model any) error
	AfterAllMigrate   func(ctx context.Context, db *gorm.DB) error
}

func WithHooks(h Hooks) Option {
	return func(o *options) { o.hooks = h }
}

// WithSchemaAutoMigrate controls whether registered auto-migrate models are migrated
// when an upgrade is needed (current version != target version).
// Default: true.
func WithSchemaAutoMigrate(enabled bool) Option {
	return func(o *options) { o.autoMigrate = enabled }
}

func (r *Registry) AutoMigrate(ctx context.Context, db *gorm.DB, targetVersion string, opts ...Option) error {
	if r == nil {
		return fmt.Errorf("automigrate: nil registry")
	}
	if db == nil {
		return fmt.Errorf("automigrate: nil db")
	}
	if targetVersion == "" {
		return fmt.Errorf("automigrate: empty target version")
	}

	cfg := options{
		store:       NewSchemaMigrationsStore(),
		lock:        NopLock{},
		logger:      nopLogger{},
		autoMigrate: true,
		compare:     normalizeCompare(nil),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.store == nil {
		cfg.store = NewSchemaMigrationsStore()
	}
	if cfg.lock == nil {
		cfg.lock = NopLock{}
	}
	if cfg.logger == nil {
		cfg.logger = nopLogger{}
	}
	cfg.compare = normalizeCompare(cfg.compare)
	compare := cfg.compare

	migrations := r.migrations.Migrations()

	applied, err := cfg.store.AppliedVersions(ctx, db)
	if err != nil {
		return err
	}
	current := currentVersionFromApplied(applied, compare)
	switch compare(current, targetVersion) {
	case 0:
		// Feature: only run schema auto-migration when an upgrade is needed.
		return nil
	case 1:
		return fmt.Errorf("downgrade not supported: current=%s target=%s", current, targetVersion)
	}

	return cfg.lock.WithLock(ctx, db, func(locked *gorm.DB) error {
		if err := cfg.store.Ensure(ctx, locked); err != nil {
			return err
		}

		// Re-read after Ensure/lock for correctness.
		applied, err := cfg.store.AppliedVersions(ctx, locked)
		if err != nil {
			return err
		}
		current := currentVersionFromApplied(applied, compare)
		switch compare(current, targetVersion) {
		case 0:
			return nil
		case 1:
			return fmt.Errorf("downgrade not supported: current=%s target=%s", current, targetVersion)
		}

		if cfg.hooks.BeforeAllMigrate != nil {
			if err := cfg.hooks.BeforeAllMigrate(ctx, locked); err != nil {
				return err
			}
		}

		if cfg.autoMigrate {
			for _, model := range r.autoMigrate.Models() {
				if err := locked.WithContext(ctx).AutoMigrate(model); err != nil {
					return err
				}
				if cfg.hooks.AfterModelMigrate != nil {
					if err := cfg.hooks.AfterModelMigrate(ctx, locked, model); err != nil {
						return err
					}
				}
			}
		}

		toRun, err := filterAndSortMigrations(migrations, applied, targetVersion, compare)
		if err != nil {
			return err
		}
		if len(toRun) == 0 {
			if cfg.hooks.AfterAllMigrate != nil {
				if err := cfg.hooks.AfterAllMigrate(ctx, locked); err != nil {
					return err
				}
			}
			return nil
		}

		tx := locked.WithContext(ctx).Begin()
		if tx.Error != nil {
			return tx.Error
		}

		var runErr error
		for _, m := range toRun {
			version := m.Version()
			cfg.logger.Infof("migrunner: applying %s", version)
			if err := m.Up(ctx, tx); err != nil {
				cfg.logger.Errorf("migrunner: migration %s failed: %v", version, err)
				if cfg.callDownOnError {
					_ = m.Down(ctx, tx)
				}
				runErr = fmt.Errorf("migration %s: %w", version, err)
				break
			}
			if err := cfg.store.RecordApplied(ctx, tx, version); err != nil {
				runErr = fmt.Errorf("record applied %s: %w", version, err)
				break
			}
		}

		if runErr != nil {
			_ = tx.Rollback()
			return runErr
		}
		if err := tx.Commit().Error; err != nil {
			return err
		}

		if cfg.hooks.AfterAllMigrate != nil {
			if err := cfg.hooks.AfterAllMigrate(ctx, locked); err != nil {
				return err
			}
		}
		return nil
	})
}

// MigrationRegistry stores registered migrations by version.
type MigrationRegistry struct {
	mu         sync.Mutex
	versions   map[string]struct{}
	migrations []Migration
}

func NewMigrationRegistry() *MigrationRegistry {
	return &MigrationRegistry{
		versions: map[string]struct{}{},
	}
}

func (r *MigrationRegistry) Register(migrations ...Migration) error {
	if r == nil {
		return fmt.Errorf("nil migration registry")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, m := range migrations {
		if m == nil {
			return fmt.Errorf("nil migration")
		}
		v := m.Version()
		if v == "" {
			return fmt.Errorf("migration with empty version")
		}
		if _, exists := r.versions[v]; exists {
			return fmt.Errorf("duplicate migration version: %s", v)
		}
		r.versions[v] = struct{}{}
		r.migrations = append(r.migrations, m)
	}
	return nil
}

func (r *MigrationRegistry) Migrations() []Migration {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Migration, len(r.migrations))
	copy(out, r.migrations)
	return out
}

func (r *MigrationRegistry) LatestVersion() string {
	return r.LatestVersionWith(nil)
}

func (r *MigrationRegistry) LatestVersionWith(compare CompareFunc) string {
	compare = normalizeCompare(compare)
	migrations := r.Migrations()
	var latest string
	for _, m := range migrations {
		v := m.Version()
		if latest == "" || compare(v, latest) > 0 {
			latest = v
		}
	}
	return latest
}

func currentVersionFromApplied(applied map[string]bool, compare CompareFunc) string {
	compare = normalizeCompare(compare)
	// Default baseline: no migrations applied.
	current := "0.0.0"
	for v, ok := range applied {
		if !ok || v == "" {
			continue
		}
		if compare(v, current) > 0 {
			current = v
		}
	}
	return current
}
