package graph

import (
	"errors"
	"maps"
	"slices"
	"sync"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	types "github.com/mutablelogic/go-media/internal/types"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Graph is a schema.Graph with a reader for each source, and a writer or a
// function for each target. Its filters, their options, and the pads which
// are linked are checked as they're added, so an edit which isn't valid
// returns an error, and leaves the graph as it was. It can be edited from
// more than one goroutine, but not while it runs.
//
// The graph owns its readers and writers once they're added: they're closed
// when their node is removed, or the graph is closed.
type Graph struct {
	mu sync.Mutex
	state
	threads int  // For the filters of a running graph, or 0 for FFmpeg's default
	run     *run // When it's running
}

// Opt is an option for a graph
type Opt func(*Graph)

// state is what an edit changes
type state struct {
	schema *schema.Graph
	nodes  map[string]*Node
	device *hardware.Device // For filters, decoders and encoders, or nil
	part   bool             // It's only the nodes which the frames of one come from
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// WithThreads sets the most threads which a filter has when the graph runs,
// rather than one for each processor, which is the default, or 0
func WithThreads(n uint) Opt {
	return func(g *Graph) { g.threads = int(n) }
}

// New returns an empty graph
func New(opts ...Opt) *Graph {
	g := &Graph{state: state{schema: schema.New(), nodes: make(map[string]*Node)}}
	for _, opt := range opts {
		opt(g)
	}
	return g
}

// Close removes every node, and closes the readers and writers. When the graph
// is running, it's stopped first, as cancelling its context does, so it can't
// be closed from a target's function.
func (g *Graph) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	for g.run != nil {
		r := g.run
		g.mu.Unlock()
		r.cancel()
		<-r.done
		g.mu.Lock()
	}
	nodes := g.list()
	g.state = state{schema: schema.New(), nodes: make(map[string]*Node), device: g.device}

	var result error
	for _, n := range nodes {
		result = errors.Join(result, n.close())
	}
	return result
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (g *Graph) String() string {
	return types.Stringify(g.Schema())
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - NODES

// Node returns the node with a name, or nil
func (g *Graph) Node(name string) *Node {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.nodes[name]
}

// Nodes returns the nodes, in the order they were added
func (g *Graph) Nodes() []*Node {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.list()
}

// AddSource adds a source, whose output pads are the reader's audio and video
// streams, by index, or those chosen with WithStreams. A pad may also be "v"
// or "a", for the best of its video or audio streams, as BestStream of the
// reader chooses. The reader is closed with the graph, unless there's an error.
//
// Video which is stored turned or mirrored, such as by a phone, and a photo with an
// EXIF orientation, is turned to be as it's displayed, before any filter, unless
// WithoutRotation is given. See Rotation of the reader for where that's from.
func (g *Graph) AddSource(name string, r *reader.Reader, opts ...SourceOpt) (*Node, error) {
	if r == nil {
		return nil, gomedia.ErrBadParameter.Withf("%s: the reader is nil", name)
	}
	var o sourceOpts
	for _, opt := range opts {
		if err := opt(&o); err != nil {
			return nil, err
		}
	}
	n := &Node{reader: r}
	return g.add(schema.NewSource(name), n, func() (err error) {
		n.live, n.shared, n.stored = o.live || r.IsDevice(), o.shared, o.stored
		n.outputs, err = sourcePads(name, r, o)
		return err
	})
}

// AddTarget adds a target, whose input pads are the writer's audio and video
// streams, by id. The writer is closed with the graph, unless there's an
// error.
//
// A writer which was made without any streams has whichever pads are linked.
// The codec of each is given with WithProfile, or is the default of the
// writer's container, and the rest of its profile is what the graph produces.
func (g *Graph) AddTarget(name string, w *writer.Writer, opts ...TargetOpt) (*Node, error) {
	if w == nil {
		return nil, gomedia.ErrBadParameter.Withf("%s: the writer is nil", name)
	}
	var o targetOpts
	n := &Node{writer: w}
	for _, opt := range opts {
		err := opt(&o)
		if n.profiles = o.profiles; err != nil {
			n.release()
			return nil, err
		}
	}
	n.shortest = o.shortest
	added, err := g.add(schema.NewTarget(name), n, func() error {
		streams := w.Streams()
		n.inputs = streamPads(name, streams)
		if len(streams) > 0 && len(n.inputs) == 0 {
			return gomedia.ErrBadParameter.Withf("%s: the writer has no audio or video streams", name)
		} else if len(streams) > 0 && len(o.profiles) > 0 {
			return gomedia.ErrBadParameter.Withf("%s: the writer's streams have their profiles", name)
		} else if len(streams) != len(n.inputs) {
			return gomedia.ErrBadParameter.Withf("%s: the writer has streams which aren't audio or video, which a graph can't write", name)
		}

		// A writer whose streams aren't known yet can have any
		n.open = len(streams) == 0
		if n.open && g.device != nil && w.Device() == nil && usesDevice(o.profiles[schema.MediaVideo], g.device) {
			w.SetHardware(g.device)
		}
		return nil
	})
	if err != nil {
		n.release()
	}
	return added, err
}

// AddFrameTarget adds a target which calls a function with each frame, for
// a program's own use. It has whichever input pads are linked, and the pad
// is the frame's stream.
func (g *Graph) AddFrameTarget(name string, fn reader.FrameFn) (*Node, error) {
	if fn == nil {
		return nil, gomedia.ErrBadParameter.Withf("%s: the function is nil", name)
	}
	return g.add(schema.NewTarget(name), &Node{fn: fn, open: true}, nil)
}

// AddFilter adds a filter which is built in, with options
func (g *Graph) AddFilter(name, filter string, opts ...schema.Option) (*Node, error) {
	node := schema.NewFilter(name, filter, opts...)
	inputs, outputs, err := filterPads(node)
	if err != nil {
		return nil, err
	}
	return g.add(node, &Node{inputs: inputs, outputs: outputs}, nil)
}

// Remove removes a node and its links, and closes its reader or writer. The
// node is removed even when closing returns an error.
func (g *Graph) Remove(name string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkRunning(); err != nil {
		return err
	}
	n := g.nodes[name]
	if err := g.schema.Remove(name); err != nil {
		return err
	}
	delete(g.nodes, name)
	return n.close()
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - LINKS

// Link links an output pad to an input pad, which have the same media type.
// A source's "v" or "a" is replaced with the index of its stream. Linking
// pads which are linked already does nothing.
func (g *Graph) Link(from, to schema.Pad) error {
	return g.edit(func(s *state) error { return s.link(from, to) })
}

// Unlink removes the link between an output pad and an input pad
func (g *Graph) Unlink(from, to schema.Pad) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkRunning(); err != nil {
		return err
	}
	return g.schema.Unlink(g.resolve(from), to)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS - TEXT AND SCHEMA

// Parse adds the filters in text, in FFmpeg's filter graph syntax, and the
// links between them, to the graph, as schema.Graph's Parse does. Every
// output pad which a chain leaves is linked to the next filter, as FFmpeg
// does: in "split,hstack", both of split's.
func (g *Graph) Parse(text string) error {
	return g.edit(func(s *state) error {
		links := len(s.schema.Links)
		nodes := make(map[string]*Node)
		if err := s.schema.ParseFunc(text, func(node schema.Node) (int, int, error) {
			inputs, outputs, err := filterPads(node)
			nodes[node.Name] = &Node{graph: g, inputs: inputs, outputs: outputs}
			return len(inputs), len(outputs), err
		}, s.resolve); err != nil {
			return err
		}
		for name, n := range nodes {
			n.node = s.schema.Node(name)
			s.nodes[name] = n
		}

		// Check the links it added, once every node is there
		for i := links; i < len(s.schema.Links); i++ {
			if err := s.checkLink(s.schema.Links[i]); err != nil {
				return err
			}
		}
		return nil
	})
}

// Text returns the graph's filters and links as text, which Parse reads into
// a graph with the same sources and targets
func (g *Graph) Text() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.schema.Text()
}

// Schema returns the graph's structure, to store it as JSON, for example,
// which can be changed without changing the graph
func (g *Graph) Schema() *schema.Graph {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.schema.Clone()
}

// Import adds the filters and links of a structure, such as one which was
// stored. Its sources and targets are added to the graph first, with the
// same names, as it only has their names.
func (g *Graph) Import(from *schema.Graph) error {
	if from == nil {
		return gomedia.ErrBadParameter.With("the graph is nil")
	} else if err := from.Validate(); err != nil {
		return err
	}
	return g.edit(func(s *state) error {
		var result error
		for _, node := range from.Nodes {
			if node.Type != schema.NodeFilter {
				if n := s.schema.Node(node.Name); n == nil {
					result = errors.Join(result, gomedia.ErrNotFound.Withf("%s: the graph has no %s with the name", node.Name, node.Type))
				} else if n.Type != node.Type {
					result = errors.Join(result, gomedia.ErrBadParameter.Withf("%s: it's a %s in the graph, not a %s", node.Name, n.Type, node.Type))
				}
				continue
			}
			inputs, outputs, err := filterPads(*node)
			if err == nil {
				err = s.add(*node, &Node{graph: g, inputs: inputs, outputs: outputs})
			}
			result = errors.Join(result, err)
		}
		if result != nil {
			return result
		}
		for _, link := range from.Links {
			result = errors.Join(result, s.link(link.From, link.To))
		}
		return result
	})
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// checkRunning returns an error when the graph is running, as it can't be
// changed
func (g *Graph) checkRunning() error {
	if g.run != nil {
		return gomedia.ErrBadParameter.With("the graph is running")
	}
	return nil
}

// edit calls a function to change a copy of the graph's state, which becomes
// the graph's when there's no error
func (g *Graph) edit(fn func(*state) error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkRunning(); err != nil {
		return err
	}
	s := state{
		schema: &schema.Graph{Nodes: slices.Clone(g.schema.Nodes), Links: slices.Clone(g.schema.Links)},
		nodes:  maps.Clone(g.nodes),
		device: g.device,
	}
	if err := fn(&s); err != nil {
		return err
	}
	g.state = s
	return nil
}

// add adds a node, after calling a function, if there's one, to set its pads.
// The graph is locked, and the node's reader or writer isn't another node's,
// so it isn't being closed by the graph.
func (g *Graph) add(node schema.Node, n *Node, pads func() error) (*Node, error) {
	n.graph = g
	if err := g.edit(func(s *state) error {
		if err := s.checkOwner(node.Name, n); err != nil {
			return err
		}
		if pads != nil {
			if err := pads(); err != nil {
				return err
			}
		}
		return s.add(node, n)
	}); err != nil {
		return nil, err
	}
	return n, nil
}

// checkOwner returns an error when a node's reader or writer is another's
func (s *state) checkOwner(name string, n *Node) error {
	for owner, other := range s.nodes {
		if n.reader != nil && other.reader == n.reader {
			return gomedia.ErrBadParameter.Withf("%s: the reader is the source %s's", name, owner)
		} else if n.writer != nil && other.writer == n.writer {
			return gomedia.ErrBadParameter.Withf("%s: the writer is the target %s's", name, owner)
		}
	}
	return nil
}

func (s *state) add(node schema.Node, n *Node) error {
	added, err := s.schema.Add(node)
	if err != nil {
		return err
	}
	n.node = added
	s.nodes[node.Name] = n
	return nil
}

func (s *state) link(from, to schema.Pad) error {
	link := schema.Link{From: s.resolve(from), To: to}
	if err := s.schema.Link(link.From, link.To); err != nil {
		return err
	}
	return s.checkLink(link)
}

// resolve returns a source's "v" or "a" pad as the index of its stream. Any
// other pad is returned as it is.
func (s *state) resolve(pad schema.Pad) schema.Pad {
	if n := s.nodes[pad.Node]; n != nil && n.reader != nil {
		for _, p := range n.outputs {
			if p.Name != "" && p.Name == pad.Pad {
				return p.Pad
			}
		}
	}
	return pad
}

// checkLink returns an error when a link's nodes don't have its pads, or the
// pads don't have the same media type
func (s *state) checkLink(link schema.Link) error {
	from, err := s.nodes[link.From.Node].output(link.From)
	if err != nil {
		return err
	}
	to, err := s.nodes[link.To.Node].input(link.To)
	if err != nil {
		return err
	}
	if to.Type != "" && from.Type != to.Type {
		return gomedia.ErrBadParameter.Withf("%s: the output is %s, and the input is %s", link, from.Type, to.Type)
	}
	return nil
}

// list returns the nodes, in the order they were added
func (s *state) list() []*Node {
	result := make([]*Node, 0, len(s.schema.Nodes))
	for _, node := range s.schema.Nodes {
		result = append(result, s.nodes[node.Name])
	}
	return result
}
