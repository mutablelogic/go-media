package graph

import (
	"maps"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	types "github.com/mutablelogic/go-media/internal/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Node is a source, filter or target in a Graph
type Node struct {
	graph   *Graph
	node    *schema.Node // The graph's schema's
	inputs  []Pad
	outputs []Pad
	open    bool // A target whose input pads are whichever are linked

	reader *reader.Reader
	writer *writer.Writer
	fn     reader.FrameFn

	profiles map[schema.MediaType]profile.Profile // For a writer without streams
	shortest bool                                 // A target which ends with its first stream

	live   bool // A source which can't wait
	shared bool // A source whose clock others share
	stored bool // A source whose video isn't turned upright

	ran   bool // A source which has been read
	ended bool // A source which was read to its end
}

// Pad is an input or output of a node
type Pad struct {
	Pad  schema.Pad       `json:"pad" help:"The pad, as node:pad." example:"cam:0"`
	Name string           `json:"name,omitempty" help:"The filter's name for the pad, or v or a for a source's best video or audio stream." example:"v"`
	Type schema.MediaType `json:"type" help:"What the pad's frames are." enum:"video,audio" example:"video"`
}

type sourceOpts struct {
	streams []int
	live    bool
	shared  bool
	stored  bool
}

// SourceOpt is an option for a source
type SourceOpt func(*sourceOpts) error

////////////////////////////////////////////////////////////////////////////////
// OPTIONS

// WithStreams chooses which of a reader's streams are a source's pads, by
// index, rather than each audio and video stream
func WithStreams(index ...int) SourceOpt {
	return func(o *sourceOpts) error {
		if len(index) == 0 {
			return gomedia.ErrBadParameter.With("no streams are chosen")
		}
		o.streams = append(o.streams, index...)
		return nil
	}
}

// WithLive says that a source can't be made to wait, such as a stream of a
// live event, as a device can't. It's read as fast as it produces frames, and
// when the graph is more than a second behind, the oldest are left out.
func WithLive() SourceOpt {
	return func(o *sourceOpts) error {
		o.live = true
		return nil
	}
}

// WithSharedClock says that a source's timestamps are from the same clock as
// those of the graph's other sources with this option, such as recordings of
// one event, so the time between them is kept. The first of them to start is
// at zero, so when one's live, the graph waits until they have each started.
// Without it, each source starts at zero.
func WithSharedClock() SourceOpt {
	return func(o *sourceOpts) error {
		o.shared = true
		return nil
	}
}

// WithoutRotation says that a source's video isn't turned upright: its frames
// are as they're stored, such as sideways for one recorded by a phone held
// upright
func WithoutRotation() SourceOpt {
	return func(o *sourceOpts) error {
		o.stored = true
		return nil
	}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (n *Node) String() string {
	return types.Stringify(n.Schema())
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Name returns the node's name
func (n *Node) Name() string {
	return n.node.Name
}

// Type returns what the node is
func (n *Node) Type() schema.NodeType {
	return n.node.Type
}

// Schema returns a copy of the node's structure: its name, type, and the
// filter and options of a filter
func (n *Node) Schema() schema.Node {
	n.graph.mu.Lock()
	defer n.graph.mu.Unlock()
	return n.schema()
}

// Pads returns the node's input and output pads. A target which takes any
// has none: a frame target, or one whose writer's streams aren't known.
func (n *Node) Pads() (inputs, outputs []Pad) {
	n.graph.mu.Lock()
	defer n.graph.mu.Unlock()
	return slices.Clone(n.inputs), slices.Clone(n.outputs)
}

// Options returns each option a filter may have, with the node's value, or
// the default
func (n *Node) Options() ([]schema.NodeOption, error) {
	return NodeOptions(n.Schema())
}

// Set sets a filter's option. It's an error when the value isn't valid, or
// it changes the filter's pads so that one which is linked isn't there. The
// options which were given by position or alias are given the filter's names.
func (n *Node) Set(name, value string) error {
	return n.SetOptions(schema.Opt(name, value))
}

// SetOptions sets a filter's options, as Set does, together: all of them, or
// none, when there's an error. It's for those which aren't valid alone, such
// as "scale"'s width, which is a size when there's no height.
func (n *Node) SetOptions(opts ...schema.Option) error {
	return n.edit(opts, func(node *schema.Node, opt schema.Option) error {
		return node.Set(opt.Name, opt.Value)
	})
}

// Delete removes a filter's option, so it has the default. It's an error in
// the same cases as Set.
func (n *Node) Delete(name string) error {
	return n.edit([]schema.Option{schema.Opt(name, "")}, func(node *schema.Node, opt schema.Option) error {
		node.Delete(opt.Name)
		return nil
	})
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (n *Node) schema() schema.Node {
	node := *n.node
	node.Options = slices.Clone(node.Options)
	return node
}

func (n *Node) close() error {
	n.release()
	if n.reader != nil {
		return n.reader.Close()
	} else if n.writer != nil {
		return n.writer.Close()
	}
	return nil
}

// edit calls a function for each option, with the filter's name for it, to
// change a copy of the node, which becomes the node when it's valid
func (n *Node) edit(opts []schema.Option, fn func(*schema.Node, schema.Option) error) error {
	n.graph.mu.Lock()
	defer n.graph.mu.Unlock()
	if err := n.graph.checkRunning(); err != nil {
		return err
	} else if n.graph.nodes[n.node.Name] != n {
		return gomedia.ErrNotFound.Withf("%s: the node isn't in the graph", n.node.Name)
	}

	// The filter's names for the options, which have one, and for the node's
	node := n.schema()
	for _, opt := range opts {
		if opt.Name == "" {
			return gomedia.ErrBadParameter.Withf("%s: the option for %q has no name", node.Name, opt.Value)
		}
	}
	current, err := ResolveOptions(node)
	if err != nil {
		return err
	}
	node.Options = opts
	if opts, err = ResolveOptions(node); err != nil {
		return err
	}
	node.Options = current
	for _, opt := range opts {
		if err := fn(&node, opt); err != nil {
			return err
		}
	}

	// Check the links with the pads it has now
	check := *n
	if check.inputs, check.outputs, err = filterPads(node); err != nil {
		return err
	}
	s := state{schema: n.graph.schema, nodes: maps.Clone(n.graph.nodes)}
	s.nodes[node.Name] = &check
	for _, link := range s.schema.Links {
		if link.From.Node == node.Name || link.To.Node == node.Name {
			if err := s.checkLink(link); err != nil {
				return err
			}
		}
	}

	n.node.Options, n.inputs, n.outputs = node.Options, check.inputs, check.outputs
	return nil
}

func (n *Node) input(pad schema.Pad) (Pad, error) {
	if n.open {
		return Pad{Pad: pad}, nil
	}
	return findPad(n.inputs, pad, "input")
}

func (n *Node) output(pad schema.Pad) (Pad, error) {
	return findPad(n.outputs, pad, "output")
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

func findPad(pads []Pad, pad schema.Pad, direction string) (Pad, error) {
	names := make([]string, 0, len(pads))
	for _, p := range pads {
		if p.Pad == pad {
			return p, nil
		}
		names = append(names, p.Pad.Pad)
	}
	return Pad{}, gomedia.ErrNotFound.Withf("%s: the node's %s pads are %v", pad, direction, names)
}

// filterPads returns a filter node's pads, or an error when the filter isn't
// built in, or its options aren't valid
func filterPads(node schema.Node) (inputs, outputs []Pad, err error) {
	in, out, err := NodePads(node)
	if err != nil {
		return nil, nil, err
	}
	pads := func(pads []schema.FilterPad) []Pad {
		result := make([]Pad, 0, len(pads))
		for i, pad := range pads {
			result = append(result, Pad{Pad: schema.NewPad(node.Name, i), Name: pad.Name, Type: pad.Type})
		}
		return result
	}
	return pads(in), pads(out), nil
}

// sourcePads returns a reader's streams as pads, with the best video stream,
// and the best audio stream to go with it, named
func sourcePads(name string, r *reader.Reader, opts sourceOpts) ([]Pad, error) {
	pads := streamPads(name, r.Streams())
	if opts.streams != nil {
		var chosen []Pad
		for _, pad := range pads {
			if index, _ := pad.Pad.Index(); slices.Contains(opts.streams, index) {
				chosen = append(chosen, pad)
			}
		}
		for _, index := range opts.streams {
			if _, err := findPad(chosen, schema.NewPad(name, index), "output"); err != nil {
				return nil, gomedia.ErrNotFound.Withf("%s: the reader has no audio or video stream %d", name, index)
			}
		}
		pads = chosen
	}
	if len(pads) == 0 {
		return nil, gomedia.ErrBadParameter.Withf("%s: the reader has no audio or video streams, or is closed", name)
	}

	// label names the pad of the best stream or, when that isn't one of those
	// chosen, the first of its type, and returns the stream's index
	label := func(label string, media schema.MediaType, best int) (int, bool) {
		i := slices.IndexFunc(pads, func(p Pad) bool {
			index, _ := p.Pad.Index()
			return p.Type == media && index == best
		})
		if i < 0 {
			i = slices.IndexFunc(pads, func(p Pad) bool { return p.Type == media })
		}
		if i < 0 {
			return 0, false
		}
		pads[i].Name = label
		index, _ := pads[i].Pad.Index()
		return index, true
	}
	var related []int
	video, _ := r.BestStream(profile.Video)
	if index, exists := label(schema.PadVideo, schema.MediaVideo, video); exists {
		related = append(related, index)
	}
	audio, _ := r.BestStream(profile.Audio, related...)
	label(schema.PadAudio, schema.MediaAudio, audio)
	return pads, nil
}

// streamPads returns the audio and video streams as pads, in order
func streamPads(name string, streams map[int]profile.Profile) []Pad {
	var result []Pad
	for _, index := range slices.Sorted(maps.Keys(streams)) {
		pad := Pad{Pad: schema.NewPad(name, index)}
		switch ff.AVMediaType(streams[index].Type()) {
		case ff.AVMEDIA_TYPE_VIDEO:
			pad.Type = schema.MediaVideo
		case ff.AVMEDIA_TYPE_AUDIO:
			pad.Type = schema.MediaAudio
		default:
			continue
		}
		result = append(result, pad)
	}
	return result
}
