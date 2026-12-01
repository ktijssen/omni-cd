package main

import (
	"reflect"
	"testing"
)

func TestWithComponent(t *testing.T) {
	comp, attrs := withComponent("Main", []any{"cluster", "a"})
	if comp != "Main" || !reflect.DeepEqual(attrs, []any{"component", "Main", "cluster", "a"}) {
		t.Fatalf("default: %q %v", comp, attrs)
	}
	comp, attrs = withComponent("Main", []any{"component", "Inventory", "machine", "m"})
	if comp != "Inventory" || !reflect.DeepEqual(attrs, []any{"component", "Inventory", "machine", "m"}) {
		t.Fatalf("explicit: %q %v", comp, attrs)
	}
}
