package schema

import (
	// Packages
	types "github.com/mutablelogic/go-media/internal/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// MediaType is what frames are
type MediaType string

// Filter is an FFmpeg filter
type Filter struct {
	Name           string         `json:"name" help:"Name of the filter." example:"scale"`
	Description    string         `json:"description,omitempty" help:"What the filter does."`
	Inputs         []FilterPad    `json:"inputs,omitempty" help:"The filter's input pads, before any which depend on its options."`
	Outputs        []FilterPad    `json:"outputs,omitempty" help:"The filter's output pads, before any which depend on its options."`
	DynamicInputs  bool           `json:"dynamic_inputs,omitempty" help:"The input pads depend on the options."`
	DynamicOutputs bool           `json:"dynamic_outputs,omitempty" help:"The output pads depend on the options."`
	Timeline       bool           `json:"timeline,omitempty" help:"The filter has the enable option, an expression for when it's used."`
	Hardware       bool           `json:"hardware,omitempty" help:"The filter can use a hardware device."`
	Options        []FilterOption `json:"options,omitempty" help:"The filter's options."`
}

// FilterPad is an input or output of a filter
type FilterPad struct {
	Name string    `json:"name" help:"Name of the pad, which may not be unique." example:"default"`
	Type MediaType `json:"type" help:"What the pad's frames are." enum:"video,audio" example:"video"`
}

// FilterOption is an option which a filter has
type FilterOption struct {
	Name       string        `json:"name" help:"Name of the option." example:"w"`
	Aliases    []string      `json:"aliases,omitempty" help:"Other names for the option." example:"width"`
	Help       string        `json:"help,omitempty" help:"What the option does."`
	Type       string        `json:"type" help:"Type of the value, which is an array of the type when it ends with _array." example:"int"`
	Default    string        `json:"default,omitempty" help:"Default value, as text." example:"bilinear"`
	Min        *float64      `json:"min,omitempty" help:"Least value, for a number."`
	Max        *float64      `json:"max,omitempty" help:"Greatest value, for a number."`
	Values     []FilterValue `json:"values,omitempty" help:"Named values, which are joined with + for flags."`
	Runtime    bool          `json:"runtime,omitempty" help:"The option can be changed while the graph runs."`
	Deprecated bool          `json:"deprecated,omitempty" help:"The option is deprecated."`
	Class      string        `json:"class,omitempty" help:"What the option is from, when it isn't the filter's own." example:"SWResampler"`
}

// FilterValue is a named value of a filter's option
type FilterValue struct {
	Name  string `json:"name" help:"Name of the value." example:"bilinear"`
	Help  string `json:"help,omitempty" help:"What the value means."`
	Value int64  `json:"value" help:"The number the name is for."`
}

// NodeOption is one of the options a filter node may have, and its value
type NodeOption struct {
	FilterOption
	Value string `json:"value" help:"The node's value, or the default when it has none." example:"640"`
	Set   bool   `json:"set" help:"The node has a value, rather than the default."`
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	MediaVideo MediaType = "video"
	MediaAudio MediaType = "audio"
)

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (f Filter) String() string {
	return types.Stringify(f)
}

func (o FilterOption) String() string {
	return types.Stringify(o)
}

func (o NodeOption) String() string {
	return types.Stringify(o)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Option returns the filter's option with a name, or an alias, or nil
func (f *Filter) Option(name string) *FilterOption {
	for i := range f.Options {
		if f.Options[i].Is(name) {
			return &f.Options[i]
		}
	}
	return nil
}

// Is returns whether a name is the option's, or one of its aliases
func (o FilterOption) Is(name string) bool {
	if o.Name == name {
		return true
	}
	for _, alias := range o.Aliases {
		if alias == name {
			return true
		}
	}
	return false
}
