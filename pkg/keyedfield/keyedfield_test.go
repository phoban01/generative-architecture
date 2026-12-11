package keyedfield

import (
	"reflect"
	"testing"
)

func TestFinalizer(t *testing.T) {
	obj := map[string]any{}
	if Finalizer(obj, "a") {
		t.Fatal("empty object has a finalizer")
	}
	SetFinalizer(obj, "a", true)
	SetFinalizer(obj, "b", true)
	SetFinalizer(obj, "a", true)
	if !Finalizer(obj, "a") || !Finalizer(obj, "b") || len(obj["metadata"].(map[string]any)["finalizers"].([]any)) != 2 {
		t.Fatalf("finalizers %v", obj)
	}
	SetFinalizer(obj, "a", false)
	SetFinalizer(obj, "b", false)
	if _, ok := obj["metadata"].(map[string]any)["finalizers"]; ok || Finalizer(obj, "a") {
		t.Fatalf("an empty list must be removed: %v", obj)
	}
}

func TestCondition(t *testing.T) {
	obj := map[string]any{"status": map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": "False", "reason": "Waiting"}}}}
	if Condition(obj, "Ready") || Condition(obj, "Paused") {
		t.Fatal("conditions read true")
	}
	SetCondition(obj, "Ready", true)
	SetCondition(obj, "Paused", false)
	conds := obj["status"].(map[string]any)["conditions"].([]any)
	want := []any{map[string]any{"type": "Ready", "status": "True", "reason": "Waiting"}, map[string]any{"type": "Paused", "status": "False"}}
	if !reflect.DeepEqual(conds, want) || !Condition(obj, "Ready") || Condition(obj, "Paused") {
		t.Fatalf("conditions %v", conds)
	}
}

func TestOwnerName(t *testing.T) {
	obj := map[string]any{}
	if OwnerName(obj, "") != "" {
		t.Fatal("empty object has an owner")
	}
	SetOwnerName(obj, "cluster.x-k8s.io/v1beta2", "Cluster", "prod")
	SetOwnerName(obj, "v1", "ConfigMap", "cfg")
	if OwnerName(obj, "Cluster") != "prod" || OwnerName(obj, "ConfigMap") != "cfg" || OwnerName(obj, "") != "prod" || OwnerName(obj, "Secret") != "" {
		t.Fatalf("owners %v", obj)
	}
	SetOwnerName(obj, "cluster.x-k8s.io/v1beta2", "Cluster", "staging")
	refs := obj["metadata"].(map[string]any)["ownerReferences"].([]any)
	if len(refs) != 2 || OwnerName(obj, "Cluster") != "staging" {
		t.Fatalf("renamed %v", refs)
	}
	SetOwnerName(obj, "", "Cluster", "")
	SetOwnerName(obj, "", "", "")
	if _, ok := obj["metadata"].(map[string]any)["ownerReferences"]; ok {
		t.Fatalf("an empty list must be removed: %v", obj)
	}
}
