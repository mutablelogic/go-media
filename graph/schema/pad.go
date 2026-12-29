package schema

import (
	"strconv"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Pad is a node's input or output, as "node:pad". The pad is its index, or
// for a source, "v" or "a" for its reader's first video or audio stream.
// A source's pads are its reader's stream indexes, and a target's are its
// writer's stream ids.
type Pad struct {
	Node string
	Pad  string
}

// Link connects an output pad to an input pad
type Link struct {
	From Pad `json:"from" help:"The output pad." example:"cam:0"`
	To   Pad `json:"to" help:"The input pad." example:"small:0"`
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	PadVideo = "v" // A source's first video stream
	PadAudio = "a" // A source's first audio stream
)

// maxPad is the greatest index a filter's pad may have, which is the most
// inputs FFmpeg's filters take. A target's stream ids may be greater.
const maxPad = 32767

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// ParsePad returns a pad from "node:pad"
func ParsePad(s string) (Pad, error) {
	node, pad, ok := strings.Cut(s, ":")
	if !ok {
		return Pad{}, gomedia.ErrBadParameter.Withf("pad %q isn't node:pad", s)
	}
	p := Pad{Node: node, Pad: pad}
	if err := p.validate(); err != nil {
		return Pad{}, err
	}
	return p, nil
}

// NewPad returns a node's pad by its index
func NewPad(node string, index int) Pad {
	return Pad{Node: node, Pad: strconv.Itoa(index)}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (p Pad) String() string {
	return p.Node + ":" + p.Pad
}

func (l Link) String() string {
	return l.From.String() + " -> " + l.To.String()
}

////////////////////////////////////////////////////////////////////////////////
// MARSHALING

// MarshalText returns the pad as "node:pad"
func (p Pad) MarshalText() ([]byte, error) {
	return []byte(p.String()), nil
}

// UnmarshalText reads the pad from "node:pad"
func (p *Pad) UnmarshalText(text []byte) error {
	pad, err := ParsePad(string(text))
	if err != nil {
		return err
	}
	*p = pad
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Index returns the pad's index, and whether it has one, rather than being
// a source's "v" or "a". An index is written one way, without zeros before
// it, so pads can be compared.
func (p Pad) Index() (int, bool) {
	if p.Pad == "" || strings.TrimLeft(p.Pad, "0123456789") != "" {
		return 0, false
	}
	index, err := strconv.Atoi(p.Pad)
	if err != nil || strconv.Itoa(index) != p.Pad {
		return 0, false
	}
	return index, true
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// validate returns an error when the pad isn't well formed
func (p Pad) validate() error {
	if !validName(p.Node) {
		return gomedia.ErrBadParameter.Withf("pad %q: invalid node name", p)
	}
	if _, ok := p.Index(); !ok && p.Pad != PadVideo && p.Pad != PadAudio {
		return gomedia.ErrBadParameter.Withf("pad %q: the pad is an index, %q or %q", p, PadVideo, PadAudio)
	}
	return nil
}
