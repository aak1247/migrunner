# migrunner

[![Status](https://img.shields.io/badge/status-stable-brightgreen)](#)
[![Go](https://img.shields.io/badge/go-%3E%3D%201.24-00ADD8?logo=go&logoColor=white)](#)
[![Go Reference](https://pkg.go.dev/badge/github.com/aak1247/migrunner.svg)](https://pkg.go.dev/github.com/aak1247/migrunner)
[![Go Report Card](https://goreportcard.com/badge/github.com/aak1247/migrunner)](https://goreportcard.com/report/github.com/aak1247/migrunner)

[English](README.md) | 中文

`migrunner` 是一个基于 GORM 的轻量数据库迁移“编排器”：负责按版本过滤/排序/执行迁移，并用独立表（`schema_migrations`）记录已应用版本。

它只解决“怎么跑迁移”的通用问题（顺序、幂等、事务、存储、锁、日志）；具体 SQL/业务变更仍由你的项目定义。

## 特性

- 迁移按版本确定性排序与过滤（`github.com/aak1247/gversions`）
- 幂等：已应用版本会跳过
- 版本迁移默认一次 `AutoMigrate()` 在一个事务里跑完（失败整体回滚）
- 仅在升级时执行（当前版本 == 目标版本会直接返回）
- 可插拔：`Store`（存储）、`Lock`（锁）、`Logger`（日志）
- 可自定义版本比较器（默认：`gversions.Compare`）
- Hooks：`BeforeAllMigrate` / `AfterModelMigrate` / `AfterAllMigrate`（例如安装插件）
- 失败时可选调用当前迁移的 `Down()`（best-effort）

## 安装

```bash
go get github.com/aak1247/migrunner@latest
```

## 用法

### 单文件风格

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

  // 1) 注册 AutoMigrate models（可选）
  type User struct {
    ID    int    `gorm:"primaryKey"`
    Name  string `gorm:"size:128;not null"`
    Email string `gorm:"size:255"`
  }
  if err := migrunner.RegisterAutoMigrate(&User{}); err != nil {
    log.Fatal(err)
  }

  // 2) 注册版本迁移（升级步骤）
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

  // 3) 执行到目标版本（B）
  if err := migrunner.AutoMigrate(ctx, db, "v0.0.2"); err != nil {
    log.Fatal(err)
  }
}
```

### 多文件风格（推荐）

把注册逻辑放在各自文件的 `init()` 里，`main` 里只负责调用 `AutoMigrate`。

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

  _ "your/module/app"        // init() 里注册 AutoMigrate models
  _ "your/module/migrations" // init() 里注册 migrations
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

## 工作流程

`AutoMigrate()` 的主要步骤：

1. 读取已应用版本（如果 store 表不存在，则视为“未应用任何版本”）
2. 比较当前版本与 `targetVersion`
3. 若当前 == 目标：直接返回（不会执行 schema AutoMigrate）
4. 否则：获取锁（可选）并确保 store 存在（默认：`schema_migrations`）
5. 若需要升级且 schema AutoMigrate 启用：对 `RegisterAutoMigrate` 注册的 models 执行 GORM AutoMigrate
6. 过滤：`未应用` 且 `version <= targetVersion`
7. 使用配置的比较器排序（默认：`gversions.Compare`）
8. 在一个事务中依次执行 `Up()`
9. 每个 `Up()` 成功后写入一条 `schema_migrations` 记录

## 版本规则

- 每个迁移都有一个 `Version() string`
- 排序/目标比较使用比较器（默认：`gversions.Compare`）：
  - 支持 `v` 前缀（`v1.2.3` 与 `1.2.3` 在排序中等价）
- 面向 Git tag 风格版本号（具体 prerelease/postrelease 规则由 `gversions` 定义）
- 建议统一使用一致的 `vX.Y.Z` 风格版本号
- 如果某个版本无需自定义迁移代码但仍希望做版本闸门，可用 `RegisterVersion("vX.Y.Z")` 作为检查点

## 进阶

### 注入 Store / Logger / Lock

可以通过 `AutoMigrate` 的 options 注入这些行为：

```go
err := migrunner.AutoMigrate(ctx, db, "v0.0.2",
  migrunner.WithStore(myStore),
  migrunner.WithLogger(myLogger),
  migrunner.WithLock(myLock),
)
```

**Logger 示例**

```go
type stdLogger struct{}

func (stdLogger) Infof(format string, args ...any)  { log.Printf("[INFO] "+format, args...) }
func (stdLogger) Errorf(format string, args ...any) { log.Printf("[ERROR] "+format, args...) }

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithLogger(stdLogger{}))
```

**Store 示例**

如果你想用自定义表结构/多租户/自定义字段等方式记录已应用版本，可以实现 `Store`：

```go
type MyStore struct{}

func (MyStore) Ensure(ctx context.Context, db *gorm.DB) error { /* ... */ return nil }
func (MyStore) AppliedVersions(ctx context.Context, db *gorm.DB) (map[string]bool, error) {
  return map[string]bool{}, nil
}
func (MyStore) RecordApplied(ctx context.Context, db *gorm.DB, version string) error { /* ... */ return nil }

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithStore(MyStore{}))
```

**Lock 示例**

分布式/多实例场景建议实现 `Lock` 防止并发跑迁移：

```go
type MyLock struct{}

func (MyLock) WithLock(ctx context.Context, db *gorm.DB, fn func(tx *gorm.DB) error) error {
  // 获取锁（advisory lock / 锁表 / redis / etc），然后：
  return fn(db)
}

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithLock(MyLock{}))
```

### 自定义版本比较器

默认使用 `gversions.Compare`。如果你需要不同的排序/比较规则，可以覆盖它：

```go
import "github.com/aak1247/gversions"

compare := func(a, b string) int {
  return gversions.CompareWithOptions(a, b, gversions.Options{
    PostreleaseSuffixOrder: []string{"hotfix", "patch"},
  })
}

_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithVersionCompare(compare))
```

### 锁（Lock）

默认不会阻止多个进程并发跑迁移。分布式/多实例场景建议实现 `Lock` 并通过 `WithLock(...)` 传入。

常见策略：

- Postgres advisory lock
- 单行锁表（`SELECT ... FOR UPDATE`）
- 外部锁（Redis / etcd 等）

### 自定义 Store

如果你已有 migrations 表、需要多租户隔离等，可以实现 `Store` 并通过 `WithStore(...)` 传入。

默认表结构等价于：

```sql
schema_migrations(version PRIMARY KEY, applied_at TIMESTAMP)
```

## 共享与复用建议

- **共享迁移包**：把 `[]migrunner.Migration` 放到一个库包里（例如 `internal/migrations`），多个服务复用同一套迁移定义
- **对齐发布版本**：迁移版本号与 release tag 对齐（`targetVersion` 控制迁移上限）
- **按租户/集群隔离**：为不同环境实现不同的 `Store`，隔离迁移历史

## 备注

- 原子性：一次 `AutoMigrate()` 里的版本迁移在一个事务内；失败会回滚该事务
- `Down()` 为 best-effort，且仅对失败的那一个迁移生效（由 `CallDownOnError` 控制）
- schema AutoMigrate（以及 hooks）在迁移事务之外执行
- 部分数据库对 DDL 的事务支持有限；如需“每个迁移独立事务”等策略，可在业务侧扩展 Runner

### Hooks

Hooks 适合做准备/清理动作（例如安装数据库扩展/插件）。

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

### 控制 schema AutoMigrate

禁用 schema AutoMigrate，把所有变更都放进版本迁移脚本里：

```go
_ = migrunner.AutoMigrate(ctx, db, "v0.0.2", migrunner.WithSchemaAutoMigrate(false))
```

### 命令式 API

如果你更希望显式传入迁移列表，也可以使用：

```go
// import "github.com/aak1247/gversions"

r, _ := migrunner.NewRunner(migrunner.RunnerConfig{
  TargetVersion: "v1.2.3",
  Compare:       gversions.Compare, // 可选（默认）
})
_ = r.Migrate(ctx, db, []migrunner.Migration{
  migrunner.FuncMigration("v1.2.2", up122, nil),
  migrunner.FuncMigration("v1.2.3", up123, nil),
})
```

## 贡献

欢迎提 issue / PR。建议保持依赖精简，并确保行为确定性（排序/过滤/执行语义）。
