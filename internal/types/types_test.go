package types_test

import (
	"testing"

	// Packages
	types "github.com/mutablelogic/go-media/internal/types"
)

func TestTypes(t *testing.T) {
	if v := types.Value(types.Ptr(5)); v != 5 {
		t.Errorf("got %v, want 5", v)
	}
	if v := types.Value[string](nil); v != "" {
		t.Errorf("got %q, want an empty string", v)
	}
	if v := types.Stringify(map[string]int{"a": 1}); v != "{\n  \"a\": 1\n}" {
		t.Errorf("got %s", v)
	}
	if v := types.Stringify(func() {}); v == "" {
		t.Error("expected an error's text")
	}
}
