// Package types has helpers for pointers, and for values as text
package types

import (
	"encoding/json"
)

// Ptr returns a pointer to a value
func Ptr[T any](v T) *T {
	return &v
}

// Value returns the value a pointer is to, or the zero value if it's nil
func Value[T any](v *T) T {
	var zero T
	if v == nil {
		return zero
	}
	return *v
}

// Stringify returns a value as indented JSON, or the error in making it
func Stringify[T any](v T) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err.Error()
	}
	return string(data)
}
