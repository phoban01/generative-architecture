package typed

import (
	"context"
	"time"
)

// Database is a minimal object a Reconciler fetches and records. Its JSON
// tags follow the usual API conventions: an inlined embedded header, a
// tagged sub-struct and an unexported field that is not serialized.
type Database struct {
	TypeMeta `json:",inline"`
	Spec     DatabaseSpec `json:"spec"`
	internal int
}

type TypeMeta struct {
	Kind string `json:"kind,omitempty"`
}

type DatabaseSpec struct {
	Size int `json:"size"`
	// Optional fields: nil reads as the zero value.
	Suspend  *bool  `json:"suspend,omitempty"`
	Deadline *int64 `json:"deadline,omitempty"`
}

// ConfigMap carries a map field, which has no path lowering.
type ConfigMap struct {
	Data map[string]string `json:"data,omitempty"`
}

type Reconciler struct{}

func (r *Reconciler) get(ctx context.Context, key string) (*Database, error) { return nil, nil }
func (r *Reconciler) record(db *Database)                                    {}

// Fetch binds both results of a summarized call and tests the error.
func (r *Reconciler) Fetch(ctx context.Context, key string) (bool, error) {
	db, err := r.get(ctx, key)
	if err != nil {
		return false, err
	}
	r.record(db)
	return true, nil
}

// Exists discards the object with the blank identifier.
func (r *Reconciler) Exists(ctx context.Context, key string) (bool, error) {
	_, err := r.get(ctx, key)
	if err != nil {
		return false, err
	}
	return true, nil
}

// Paused reads two optional fields: a nil test and a dereference of a
// *bool, and a nil test and a dereference of an *int64.
func (r *Reconciler) Paused(db *Database) bool {
	if db.Spec.Suspend != nil && *db.Spec.Suspend {
		return true
	}
	if db.Spec.Deadline == nil {
		return false
	}
	return *db.Spec.Deadline > 3
}

func (r *Reconciler) nextRun(db *Database) (*time.Time, error) { return nil, nil }

// Schedule takes decisions on a time the model does not hold: the call that
// computes it is declared outside the model, its error bound to a choice,
// and the tests on the time are choices.
func (r *Reconciler) Schedule(db *Database) (bool, error) {
	due, err := r.nextRun(db)
	if err != nil {
		return false, nil
	}
	if due.IsZero() {
		return false, nil
	}
	var last *time.Time
	last = due
	if last != nil {
		db.Spec.Deadline = nil
	}
	return true, nil
}

func (r *Reconciler) counter(db *Database) (*int, error) { return nil, nil }

// Count returns a value a helper computes: the helper call is outside the
// model and its pointer result is bound to a literal.
func (r *Reconciler) Count(db *Database) int {
	c, _ := r.counter(db)
	return *c
}
