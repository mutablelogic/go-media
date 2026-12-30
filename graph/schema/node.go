package schema

import (
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// NodeType is what a node of a graph is
type NodeType string

// Option is one of a filter's options. A filter's first options may be given
// by their position, without a name, as in "scale=640:-2", which is resolved
// to the filter's option from its position when the graph is built.
type Option struct {
	Name  string `json:"name,omitempty" help:"Option name, or empty for an option given by its position." example:"w"`
	Value string `json:"value" help:"Option value." example:"640"`
}

// Node is a source of frames, a filter, or a target for frames, in a graph.
// A source's output pads are its reader's streams, a target's input pads are
// its writer's streams, and a filter's pads are the filter's.
type Node struct {
	Name    string   `json:"name" help:"Name of the node, unique in its graph." example:"small"`
	Type    NodeType `json:"type" help:"What the node is." enum:"source,filter,target" example:"filter"`
	Filter  string   `json:"filter,omitempty" help:"The filter, for a filter node." example:"scale"`
	Options []Option `json:"options,omitempty" help:"The filter's options, in order, for a filter node."`
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	NodeSource NodeType = "source" // Frames from a reader's streams
	NodeFilter NodeType = "filter" // An FFmpeg filter
	NodeTarget NodeType = "target" // Frames to a writer's streams, or a function
)

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// NewSource returns a source node
func NewSource(name string) Node {
	return Node{Name: name, Type: NodeSource}
}

// NewFilter returns a filter node, of an FFmpeg filter, with options
func NewFilter(name, filter string, opts ...Option) Node {
	return Node{Name: name, Type: NodeFilter, Filter: filter, Options: opts}
}

// NewTarget returns a target node
func NewTarget(name string) Node {
	return Node{Name: name, Type: NodeTarget}
}

// Opt returns a named option
func Opt(name, value string) Option {
	return Option{Name: name, Value: value}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (n Node) String() string {
	return types.Stringify(n)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Get returns a named option's value, and whether the node has it. When the
// option is given more than once, it's the last, which is the one FFmpeg uses.
func (n *Node) Get(name string) (string, bool) {
	if i := n.option(name); i >= 0 {
		return n.Options[i].Value, true
	}
	return "", false
}

// Set sets a filter node's named option, replacing its value, or adding it
// after the others
func (n *Node) Set(name, value string) error {
	if n.Type != NodeFilter {
		return gomedia.ErrBadParameter.Withf("%s: a %s has no options", n.Name, n.Type)
	} else if !validOption(name) {
		return gomedia.ErrBadParameter.Withf("invalid option name %q", name)
	}
	if i := n.option(name); i >= 0 {
		n.Options[i].Value = value
	} else {
		n.Options = append(n.Options, Opt(name, value))
	}
	return nil
}

// Delete removes a named option, each time it's given, and returns whether
// the node had it
func (n *Node) Delete(name string) bool {
	if n.option(name) < 0 {
		return false
	}
	n.Options = slices.DeleteFunc(n.Options, func(opt Option) bool { return opt.Name == name })
	return true
}

// Validate returns an error when the node isn't well formed. Whether its
// filter exists, and has its options, isn't checked.
func (n Node) Validate() error {
	if !validName(n.Name) {
		return gomedia.ErrBadParameter.Withf("invalid node name %q", n.Name)
	}
	switch n.Type {
	case NodeSource, NodeTarget:
		if n.Filter != "" || len(n.Options) > 0 {
			return gomedia.ErrBadParameter.Withf("%s: a %s has no filter or options", n.Name, n.Type)
		}
	case NodeFilter:
		if !validName(n.Filter) {
			return gomedia.ErrBadParameter.Withf("%s: invalid filter %q", n.Name, n.Filter)
		}
		for i, opt := range n.Options {
			if opt.Name == "" {
				// An option given by its position only comes before the
				// named ones, as FFmpeg reads them
				if i > 0 && n.Options[i-1].Name != "" {
					return gomedia.ErrBadParameter.Withf("%s: an option without a name follows one with a name", n.Name)
				}
			} else if !validOption(opt.Name) {
				return gomedia.ErrBadParameter.Withf("%s: invalid option name %q", n.Name, opt.Name)
			}
		}
	default:
		return gomedia.ErrBadParameter.Withf("%s: invalid node type %q", n.Name, n.Type)
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// option returns the index of the last option with a name, or -1. An option
// given by its position has no name, so it isn't found.
func (n *Node) option(name string) int {
	if name != "" {
		for i := len(n.Options) - 1; i >= 0; i-- {
			if n.Options[i].Name == name {
				return i
			}
		}
	}
	return -1
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// validName returns whether a node's or filter's name is valid: a letter,
// then letters, digits, "_" or "-"
func validName(name string) bool {
	for i, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return name != ""
}

// validOption returns whether an option's name is valid: the characters an
// FFmpeg option's key may have
func validOption(name string) bool {
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_' || c == '-' || c == '.' || c == '/':
		default:
			return false
		}
	}
	return name != ""
}
