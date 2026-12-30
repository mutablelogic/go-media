package profile

import (
	"encoding/json"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Metadata is a JSON-friendly key/value view of a gomedia.Metadata entry -
// binary payloads (e.g. artwork) aren't represented here.
type Metadata struct {
	Key   string `json:"key" help:"Metadata tag name, e.g. \"title\", \"artist\", \"language\"." example:"title"`
	Value string `json:"value,omitempty" help:"Metadata tag value." example:"Sample Track"`
	Any   any    `json:"any,omitempty" help:"Metadata tag value, as a JSON-friendly type (string, number, bool, array, or object)."`
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

////////////////////////////////////////////////////////////////////////////////
// MARSHALING

// MarshalJSON omits Any from the output when it's redundant with Value -
// e.g. a metadata handler whose stored value is already a plain string, so
// Any() and Value() return the exact same thing. Any exists to carry richer
// JSON-friendly types (numbers, bools, slices, objects) beyond what the
// display string can hold; showing both when Any adds nothing over Value is
// just noise.
func (m Metadata) MarshalJSON() ([]byte, error) {
	type jsonMetadata Metadata
	out := jsonMetadata(m)
	if s, ok := m.Any.(string); ok && s == m.Value {
		out.Any = nil
	}
	return json.Marshal(out)
}

// NewMetadataList converts gomedia.Metadata entries (an interface - which
// encoding/json can marshal but never unmarshal, having no concrete type to
// instantiate) to the JSON-friendly, round-trippable Metadata shape.
func NewMetadataList(entries []gomedia.Metadata) []Metadata {
	if len(entries) == 0 {
		return nil
	}
	result := make([]Metadata, 0, len(entries))
	for _, e := range entries {
		if e == nil {
			continue
		}
		result = append(result, Metadata{Key: e.Key(), Value: e.Value(), Any: e.Any()})
	}
	return result
}
