// Package conditions stands in for Cluster API's condition helpers, which
// the frontend matches by the last element of the package path and the
// function names (ADR-0015).
package conditions

import "sigs.k8s.io/controller-runtime/pkg/client"

// Condition is a status condition.
type Condition struct{ Type, Status string }

// MarkTrue sets the condition's status to True.
func MarkTrue(to client.Object, t string) {}

// MarkFalse sets the condition's status to False with a reason.
func MarkFalse(to client.Object, t, reason, severity, format string, args ...any) {}

// MarkUnknown sets the condition's status to Unknown.
func MarkUnknown(to client.Object, t, reason, format string, args ...any) {}

// Delete removes the condition.
func Delete(to client.Object, t string) {}

// IsTrue reports whether the condition's status is True.
func IsTrue(from client.Object, t string) bool { return false }

// IsFalse reports whether the condition's status is False.
func IsFalse(from client.Object, t string) bool { return false }

// Get returns the condition, or nil.
func Get(from client.Object, t string) *Condition { return nil }
