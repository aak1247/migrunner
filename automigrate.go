package migrunner

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"gorm.io/gorm"
)

// ModelRegistry collects GORM models that should be passed to AutoMigrate.
// It is intentionally generic and independent from any specific application's entity package.
type ModelRegistry struct {
	mu       sync.Mutex
	models   []any
	modelSet map[reflect.Type]struct{}
}

func NewModelRegistry() *ModelRegistry {
	return &ModelRegistry{
		modelSet: map[reflect.Type]struct{}{},
	}
}

func modelTypeKey(model any) (reflect.Type, bool) {
	if model == nil {
		return nil, false
	}
	t := reflect.TypeOf(model)
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil, false
	}
	return t, true
}

// Register adds models to the registry. Duplicate struct types are ignored.
func (r *ModelRegistry) Register(models ...any) error {
	if r == nil {
		return fmt.Errorf("nil registry")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, m := range models {
		t, ok := modelTypeKey(m)
		if !ok {
			return fmt.Errorf("invalid model (expect struct or pointer-to-struct): %T", m)
		}
		if _, exists := r.modelSet[t]; exists {
			continue
		}
		r.modelSet[t] = struct{}{}
		r.models = append(r.models, m)
	}
	return nil
}

// Models returns a copy of the registered models slice.
func (r *ModelRegistry) Models() []any {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]any, len(r.models))
	copy(out, r.models)
	return out
}

// AutoMigrate runs GORM AutoMigrate for all registered models.
func (r *ModelRegistry) AutoMigrate(ctx context.Context, db *gorm.DB) error {
	if r == nil {
		return fmt.Errorf("nil registry")
	}
	if db == nil {
		return fmt.Errorf("nil db")
	}
	models := r.Models()
	if len(models) == 0 {
		return nil
	}
	return db.WithContext(ctx).AutoMigrate(models...)
}

// AutoMigrateModels runs GORM AutoMigrate for models registered via RegisterAutoMigrate.
func AutoMigrateModels(ctx context.Context, db *gorm.DB) error {
	return Default.AutoMigrateModels(ctx, db)
}
