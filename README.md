# migrunner

[![Status](https://img.shields.io/badge/status-stable-brightgreen)](#)
[![Go](https://img.shields.io/badge/go-%3E%3D%201.24-00ADD8?logo=go&logoColor=white)](#)
[![Go Reference](https://pkg.go.dev/badge/github.com/aak1247/migrunner.svg)](https://pkg.go.dev/github.com/aak1247/migrunner)
[![Go Report Card](https://goreportcard.com/badge/github.com/aak1247/migrunner)](https://goreportcard.com/report/github.com/aak1247/migrunner)

English | [中文](README.zh-CN.md)

`migrunner` is a small, dependency-light database migration orchestrator for Go projects using GORM.
It stores applied migration versions in a dedicated table (`schema_migrations`) and executes versioned migrations deterministically.

This module focuses on orchestration (ordering, filtering, idempotency, transactions). Your application owns the actual migration contents.

## Features

- Deterministic ordering and filtering by version (`github.com/aak1247/gversions`)
- Idempotent: already-applied versions are skipped
- Single-transaction execution for versioned migrations per `AutoMigrate()` call
- Schema AutoMigrate runs only during upgrades (skipped when current == target)
- Pluggable storage (`Store`), locking (`Lock`), and logging (`Logger`)
- Customizable version comparator (default: `gversions.Compare`)
- Hooks: `BeforeAllMigrate`, `AfterModelMigrate`, `AfterAllMigrate` (e.g. install plugins)
- Optional best-effort `Down()` on failure

## Install

```bash
go get github.com/aak1247/migrunner@latest
```

## Usage

### Single-file style

```go
package main

import (
  "context"
  "log"

  "github.com/aak1247/migrunner"
  "gorm.io/driver/sqlite"
  "gorm.io/gorm"
)

func main() {
  ctx := context.Background()

  db, err := gorm.Open(sqlite.Open("file:test.db?cache=shared&mode=memory"), &gorm.Config{})
  if err != nil {
    log.Fatal(err)
  }

  // 1) Register AutoMigrate models (optional).
  type User struct {
    ID    int    `gorm:"primaryKey"`
    Name  string `gorm:"size:128;not null"`
    Email string `gorm:"size:255"`
  }
  if err := migrunner.RegisterAutoMigrate(&User{}); err != nil {
    log.Fatal(err)
  }

  // 2) Register versioned migrations.
  if err := migrunner.RegisterFuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
    return tx.Exec(`CREATE TABLE legacy_table (id INTEGER PRIMARY KEY)`).Error
  }, nil); err != nil {
    log.Fatal(err)
  }
  if err := migrunner.RegisterFuncMigration("v0.0.2", func(ctx context.Context, tx *gorm.DB) error {
    return tx.Exec(`ALTER TABLE legacy_table ADD COLUMN note TEXT`).Error
  }, nil); err != nil {
    log.Fatal(err)
  }

  // 3) Apply up to target version (B).
  if err := migrunner.AutoMigrate(ctx, db, "v0.0.2"); err != nil {
    log.Fatal(err)
  }
}
```

### Multi-file style (recommended)

This pattern keeps registrations in `init()` functions close to the schema/migration code, and keeps `main` simple.

```go
// schema.go
package app

import "github.com/aak1247/migrunner"

type User struct {
  ID    int    `gorm:"primaryKey"`
  Name  string `gorm:"size:128;not null"`
  Email string `gorm:"size:255"`
}

func init() {
  _ = migrunner.RegisterAutoMigrate(&User{})
}
```

```go
// migrations/0_0_0_TO_0_0_1.go
package migrations

import (
  "context"

  "github.com/aak1247/migrunner"
  "gorm.io/gorm"
)

func init() {
  _ = migrunner.RegisterFuncMigration("v0.0.1", func(ctx context.Context, tx *gorm.DB) error {
    return tx.Exec(`CREATE TABLE legacy_table (id INTEGER PRIMARY KEY)`).Error
  }, nil)
}
```

```go
// main.go
package main

import (
  "context"
  "log"

  "github.com/aak1247/migrunner"
  "gorm.io/driver/postgres"
  "gorm.io/gorm"

  _ "your/module/app"          // registers AutoMigrate models in init()
  _ "your/module/migrations"   // registers migrations in init()
)

func main() {
  ctx := context.Background()
  db, err := gorm.Open(postgres.Open("..."), &gorm.Config{})
  if err != nil {
    log.Fatal(err)
  }

  if err := migrunner.AutoMigrate(ctx, db, "v0.0.1"); err != nil {
    log.Fatal(err)
  }
}
```

## How it works

`AutoMigrate()` does the following:

1. Reads applied versions (if the store table does not exist yet, it treats it as “no versions applied”)
2. Compares current version with `targetVersion`
3. If current == target: returns immediately (no schema AutoMigrate)
4. Otherwise: acquires a lock (optional) and ensures the store exists (default: `schema_migrations`)
5. If upgrading and schema AutoMigrate is enabled: runs GORM AutoMigrate for models registered via `RegisterAutoMigrate`
6. Filters migrations: `not applied` and `version <= targetVersion`
7. Sorts by the configured comparator (default: `gversions.Compare`)
8. Runs all selected migrations in a single DB transaction
9. After each successful `Up()`, inserts a row into `schema_migrations`

## Versioning rules

- Each migration has a `Version() string`
- Ordering and target comparisons use a comparator (default: `gversions.Compare`):
  - supports `v` prefix (`v1.2.3` and `1.2.3` are equivalent in ordering)
- Designed for Git-tag-style versions (supports prerelease/postrelease ordering as defined by `gversions`)
- Recommended: use consistent `vX.Y.Z`-style versions across your codebase
- If a release needs no custom migration code but you still want version gating, use `RegisterVersion("vX.Y.Z")` as a checkpoint

## Advanced

### Inject Store / Logger / Lock

You can inject these behaviors via options on `AutoMigrate`:

```go
err := migrunner.AutoMigrate(ctx, db, "v0.0.2",
  migrunner.WithStore(myStore),
  migrunner.WithLogger(myLogger),
  migrunner.WithLock(myLock),
)
```

**Logger example**

```go
type stdLogger struct{}

func (stdLogger) Infof(format string, args ...any)  { log.Printf("[INFO] "+format, args...) }
func (stdLogger) Errorf(format string, args ...any) { log.Printf("[ERROR] "+format, args...) }

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithLogger(stdLogger{}))
```

**Store example**

Implement `Store` if you want to store applied versions elsewhere (different table name, multi-tenant, custom columns, etc.):

```go
type MyStore struct{}

func (MyStore) Ensure(ctx context.Context, db *gorm.DB) error { /* ... */ return nil }
func (MyStore) AppliedVersions(ctx context.Context, db *gorm.DB) (map[string]bool, error) {
  return map[string]bool{}, nil
}
func (MyStore) RecordApplied(ctx context.Context, db *gorm.DB, version string) error { /* ... */ return nil }

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithStore(MyStore{}))
```

**Lock example**

Implement `Lock` to prevent concurrent migrations (across processes/instances):

```go
type MyLock struct{}

func (MyLock) WithLock(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
  // acquire lock (advisory lock / lock table / redis / etc), then:
  return fn(db)
}

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithLock(MyLock{}))
```

### Custom version comparator

By default, migrunner uses `gversions.Compare`. You can override it if you need different ordering rules:

```go
import "github.com/aak1247/gversions"

compare := func(a, b string) int {
  return gversions.CompareWithOptions(a, b, gversions.Options{
    PostreleaseSuffixOrder: []string{"hotfix", "patch"},
  })
}

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithVersionCompare(compare))
```

### Locking

By default, `migrunner` does not prevent multiple processes from running migrations concurrently.
If you run migrations in distributed environments, implement `Lock` and pass it via `WithLock(...)`.

Typical strategies:

- Postgres advisory locks
- A single-row lock table (`SELECT ... FOR UPDATE`)
- External locks (Redis, etcd)

### Custom store

If you already have a migrations table or need multi-tenant behavior, implement `Store` and provide it via `WithStore(...)`.
The default store uses:

```sql
schema_migrations(version PRIMARY KEY, applied_at TIMESTAMP)
```

## Sharing & reuse

Recommended patterns:

- **Shared migrations package**: put a `[]migrunner.Migration` in a library package (e.g. `internal/migrations`) and reuse it across services.
- **Release-aligned migrations**: make the migration version match your release tag (e.g. migration `v1.4.0` runs when `targetVersion` is `v1.4.0`).
- **One runner, many stores**: implement a `Store` per tenant/cluster if you need isolated migration histories.

## Notes

- Atomicity: versioned migrations in one `AutoMigrate()` call run in one transaction; a failure rolls back that transaction.
- `Down()` is best-effort and only runs for the failing migration (controlled by `CallDownOnError`).
- Schema AutoMigrate (and hooks) run outside the migration transaction.
- Some databases do not allow certain DDL statements inside a transaction. If you need per-migration transaction control, consider extending the runner in your codebase.

### Hooks

Hooks are useful for preparation/cleanup steps (e.g. installing DB extensions/plugins).

```go
hooks := migrunner.Hooks{
  BeforeAllMigrate: func(ctx context.Context, db *gorm.DB) error {
    return db.Exec(`SELECT 1`).Error
  },
  AfterModelMigrate: func(ctx context.Context, db *gorm.DB, model any) error {
    return nil
  },
  AfterAllMigrate: func(ctx context.Context, db *gorm.DB) error {
    return nil
  },
}

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithHooks(hooks))
```

### Control schema AutoMigrate

Disable schema AutoMigrate and keep all changes in versioned migrations:

```go
_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithSchemaAutoMigrate(false))
```

### Imperative API

If you prefer to control the migration list explicitly, you can use the `Runner` API:

```go
// import "github.com/aak1247/gversions"

r, _ := migrunner.NewRunner(migrunner.RunnerConfig{
  TargetVersion: "v1.2.3",
  Compare:       gversions.Compare, // optional (default)
})
_ = r.Migrate(ctx, db, []migrunner.Migration{
  migrunner.FuncMigration("v1.2.2", up122, nil),
  migrunner.FuncMigration("v1.2.3", up123, nil),
})
```

## Contributing

Issues and pull requests are welcome. Please keep the dependency footprint small and preserve deterministic behavior.
