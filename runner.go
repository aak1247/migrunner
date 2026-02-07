package migrunner

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"gorm.io/gorm"
)

type Logger interface {
	Infof(format string, args ...any)
	Errorf(format string, args ...any)
}

type nopLogger struct{}

func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

type Lock interface {
	WithLock(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error
}

type NopLock struct{}

func (NopLock) WithLock(_ context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
	return fn(db)
}

type Migration interface {
	Version() string
	Up(ctx context.Context, tx *gorm.DB) error
	Down(ctx context.Context, tx *gorm.DB) error
}

type FuncMigrationDef struct {
	V    string
	UpFn func(ctx context.Context, tx *gorm.DB) error
	// DownFn is optional. If nil, Down is a no-op.
	DownFn func(ctx context.Context, tx *gorm.DB) error
}

func (m FuncMigrationDef) Version() string { return m.V }

func (m FuncMigrationDef) Up(ctx context.Context, tx *gorm.DB) error {
	if m.UpFn == nil {
		return fmt.Errorf("migration %s: Up is nil", m.V)
	}
	return m.UpFn(ctx, tx)
}

func (m FuncMigrationDef) Down(ctx context.Context, tx *gorm.DB) error {
	if m.DownFn == nil {
		return nil
	}
	return m.DownFn(ctx, tx)
}

func FuncMigration(version string, up func(ctx context.Context, tx *gorm.DB) error, down func(ctx context.Context, tx *gorm.DB) error) Migration {
	return FuncMigrationDef{V: version, UpFn: up, DownFn: down}
}

type Store interface {
	Ensure(ctx context.Context, db *gorm.DB) error
	AppliedVersions(ctx context.Context, db *gorm.DB) (map[string]bool, error)
	RecordApplied(ctx context.Context, db *gorm.DB, version string) error
}

type RunnerConfig struct {
	TargetVersion string
	Store         Store
	Lock          Lock
	Logger        Logger
	Compare       CompareFunc

	// CallDownOnError controls whether to call the failing migration's Down when Up fails.
	// Note: the entire transaction will be rolled back regardless; Down is best-effort cleanup.
	CallDownOnError bool
}

type Runner struct {
	target          string
	store           Store
	lock            Lock
	log             Logger
	callDownOnError bool
	compare         CompareFunc
}

func NewRunner(cfg RunnerConfig) (*Runner, error) {
	store := cfg.Store
	if store == nil {
		store = NewSchemaMigrationsStore()
	}
	lock := cfg.Lock
	if lock == nil {
		lock = NopLock{}
	}
	log := cfg.Logger
	if log == nil {
		log = nopLogger{}
	}
	compare := normalizeCompare(cfg.Compare)

	return &Runner{
		target:          cfg.TargetVersion,
		store:           store,
		lock:            lock,
		log:             log,
		callDownOnError: cfg.CallDownOnError,
		compare:         compare,
	}, nil
}

func (r *Runner) Migrate(ctx context.Context, db *gorm.DB, migrations []Migration) error {
	if db == nil {
		return fmt.Errorf("migrate: nil db")
	}
	if r == nil || r.store == nil {
		return fmt.Errorf("migrate: nil runner/store")
	}

	target := r.target
	if target == "" {
		target = "0.0.0"
	}

	return r.lock.WithLock(ctx, db, func(locked *gorm.DB) error {
		if err := r.store.Ensure(ctx, locked); err != nil {
			return err
		}

		applied, err := r.store.AppliedVersions(ctx, locked)
		if err != nil {
			return err
		}

		toRun, err := filterAndSortMigrations(migrations, applied, target, r.compare)
		if err != nil {
			return err
		}
		if len(toRun) == 0 {
			return nil
		}

		tx := locked.WithContext(ctx).Begin()
		if tx.Error != nil {
			return tx.Error
		}

		var runErr error
		for _, m := range toRun {
			version := m.Version()
			r.log.Infof("migrunner: applying %s", version)
			if err := m.Up(ctx, tx); err != nil {
				r.log.Errorf("migrunner: migration %s failed: %v", version, err)
				if r.callDownOnError {
					_ = m.Down(ctx, tx)
				}
				runErr = fmt.Errorf("migration %s: %w", version, err)
				break
			}
			if err := r.store.RecordApplied(ctx, tx, version); err != nil {
				runErr = fmt.Errorf("record applied %s: %w", version, err)
				break
			}
		}

		if runErr != nil {
			_ = tx.Rollback()
			return runErr
		}
		return tx.Commit().Error
	})
}

func filterAndSortMigrations(migrations []Migration, applied map[string]bool, target string, compare CompareFunc) ([]Migration, error) {
	if applied == nil {
		applied = map[string]bool{}
	}
	compare = normalizeCompare(compare)

	seen := map[string]bool{}
	out := make([]Migration, 0, len(migrations))

	for _, m := range migrations {
		if m == nil {
			return nil, fmt.Errorf("nil migration")
		}
		v := m.Version()
		if v == "" {
			return nil, fmt.Errorf("migration with empty version")
		}
		if seen[v] {
			return nil, fmt.Errorf("duplicate migration version: %s", v)
		}
		seen[v] = true

		if applied[v] {
			continue
		}
		if compare(v, target) <= 0 {
			out = append(out, m)
		}
	}

	sort.Slice(out, func(i, j int) bool {
		return compare(out[i].Version(), out[j].Version()) < 0
	})

	// Extra safety: ensure monotonic increase and no version > target.
	for _, m := range out {
		if compare(m.Version(), target) > 0 {
			return nil, errors.New("internal: filtered migration exceeds target")
		}
	}

	return out, nil
}
