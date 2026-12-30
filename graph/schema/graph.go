package schema

import (
	"errors"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Graph is the nodes of a graph, and the links between their pads. It's
// the graph's structure, which isn't checked against FFmpeg's filters, so
// it can be built, edited and stored without them.
//
// A link's output pad is a source's or a filter's, and its input pad is a
// filter's or a target's. An input pad has one link, and a filter's output
// pad has one: a source's output pad may have more than one, as each is
// given its own copy of the frames.
type Graph struct {
	Nodes []*Node `json:"nodes" help:"The graph's nodes."`
	Links []Link  `json:"links" help:"The links between the nodes' pads."`
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// New returns an empty graph
func New() *Graph {
	return &Graph{Nodes: []*Node{}, Links: []Link{}}
}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (g Graph) String() string {
	return types.Stringify(g)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Node returns the node with a name, or nil
func (g *Graph) Node(name string) *Node {
	for _, n := range g.Nodes {
		if n != nil && n.Name == name {
			return n
		}
	}
	return nil
}

// Add adds a node, whose name isn't one of the graph's, and returns it
func (g *Graph) Add(node Node) (*Node, error) {
	if err := node.Validate(); err != nil {
		return nil, err
	} else if g.Node(node.Name) != nil {
		return nil, gomedia.ErrBadParameter.Withf("%s: a node has the name", node.Name)
	}
	n := &node
	n.Options = slices.Clone(n.Options)
	g.Nodes = append(g.Nodes, n)
	return n, nil
}

// Remove removes a node, and its links
func (g *Graph) Remove(name string) error {
	i := slices.IndexFunc(g.Nodes, func(n *Node) bool { return n != nil && n.Name == name })
	if i < 0 {
		return gomedia.ErrNotFound.Withf("%s: no node has the name", name)
	}
	g.Nodes = slices.Delete(g.Nodes, i, i+1)
	g.Links = slices.DeleteFunc(g.Links, func(l Link) bool {
		return l.From.Node == name || l.To.Node == name
	})
	return nil
}

// Link links an output pad to an input pad, unless that makes a cycle.
// Linking pads which are linked already does nothing.
func (g *Graph) Link(from, to Pad) error {
	link := Link{From: from, To: to}
	if slices.Contains(g.Links, link) {
		return nil
	} else if err := g.checkLink(link); err != nil {
		return err
	}
	g.Links = append(g.Links, link)
	if g.cycle() != "" {
		g.Links = g.Links[:len(g.Links)-1]
		return gomedia.ErrBadParameter.Withf("%s: the links make a cycle", link)
	}
	return nil
}

// Unlink removes the link between an output pad and an input pad
func (g *Graph) Unlink(from, to Pad) error {
	i := slices.Index(g.Links, Link{From: from, To: to})
	if i < 0 {
		return gomedia.ErrNotFound.Withf("%s isn't linked to %s", from, to)
	}
	g.Links = slices.Delete(g.Links, i, i+1)
	return nil
}

// Validate returns the errors in the graph's structure: nodes which aren't
// well formed, or have the same name, links which aren't allowed, and
// links which make a cycle. Whether the filters exist, and their pads and
// options, are checked when the graph is built.
func (g *Graph) Validate() error {
	var result error

	// Nodes, with their names once
	names := make(map[string]bool, len(g.Nodes))
	for _, n := range g.Nodes {
		if n == nil {
			result = errors.Join(result, gomedia.ErrBadParameter.With("a node is nil"))
			continue
		}
		if err := n.Validate(); err != nil {
			result = errors.Join(result, err)
		} else if names[n.Name] {
			result = errors.Join(result, gomedia.ErrBadParameter.Withf("%s: more than one node has the name", n.Name))
		}
		names[n.Name] = true
	}

	// Links, each checked against those before it
	check := Graph{Nodes: g.Nodes}
	for _, link := range g.Links {
		if slices.Contains(check.Links, link) {
			result = errors.Join(result, gomedia.ErrBadParameter.Withf("%s is linked more than once", link))
		} else if err := check.checkLink(link); err != nil {
			result = errors.Join(result, err)
		} else {
			check.Links = append(check.Links, link)
		}
	}

	// Cycles
	if node := g.cycle(); node != "" {
		result = errors.Join(result, gomedia.ErrBadParameter.Withf("%s: its links make a cycle", node))
	}

	return result
}

// Clone returns a copy of the graph, whose nodes can be changed without
// changing the graph's
func (g *Graph) Clone() *Graph {
	clone := &Graph{Nodes: make([]*Node, 0, len(g.Nodes)), Links: slices.Clone(g.Links)}
	for _, n := range g.Nodes {
		if n != nil {
			node := *n
			node.Options = slices.Clone(n.Options)
			clone.Nodes = append(clone.Nodes, &node)
		}
	}
	return clone
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// checkLink returns an error when the link can't be added to the graph
func (g *Graph) checkLink(link Link) error {
	if err := link.From.validate(); err != nil {
		return err
	} else if err := link.To.validate(); err != nil {
		return err
	}

	// The output pad is a source's or a filter's
	from := g.Node(link.From.Node)
	switch {
	case from == nil:
		return gomedia.ErrNotFound.Withf("%s: no node has the name", link.From.Node)
	case from.Type == NodeTarget:
		return gomedia.ErrBadParameter.Withf("%s: a target has no output pads", link.From)
	case from.Type == NodeFilter && !isFilterPad(link.From):
		return gomedia.ErrBadParameter.Withf("%s: a filter's pad is an index up to %d", link.From, maxPad)
	}

	// The input pad is a filter's or a target's
	to := g.Node(link.To.Node)
	switch {
	case to == nil:
		return gomedia.ErrNotFound.Withf("%s: no node has the name", link.To.Node)
	case to.Type == NodeSource:
		return gomedia.ErrBadParameter.Withf("%s: a source has no input pads", link.To)
	case to.Type == NodeFilter && !isFilterPad(link.To):
		return gomedia.ErrBadParameter.Withf("%s: a filter's pad is an index up to %d", link.To, maxPad)
	case !isIndex(link.To):
		return gomedia.ErrBadParameter.Withf("%s: a target's pad is an index", link.To)
	}

	// An input pad has one link, and a filter's output pad has one
	for _, other := range g.Links {
		if other.To == link.To {
			return gomedia.ErrBadParameter.Withf("%s is linked from %s", link.To, other.From)
		} else if from.Type == NodeFilter && other.From == link.From {
			return gomedia.ErrBadParameter.Withf("%s is linked to %s", link.From, other.To)
		}
	}

	return nil
}

// cycle returns the name of a node in a cycle, or empty
func (g *Graph) cycle() string {
	const (
		unvisited = iota
		visiting
		visited
	)
	state := make(map[string]int, len(g.Nodes))
	next := make(map[string][]string, len(g.Nodes))
	for _, link := range g.Links {
		next[link.From.Node] = append(next[link.From.Node], link.To.Node)
	}
	var visit func(name string) string
	visit = func(name string) string {
		switch state[name] {
		case visiting:
			return name
		case visited:
			return ""
		}
		state[name] = visiting
		for _, to := range next[name] {
			if node := visit(to); node != "" {
				return node
			}
		}
		state[name] = visited
		return ""
	}
	for _, n := range g.Nodes {
		if n != nil {
			if node := visit(n.Name); node != "" {
				return node
			}
		}
	}
	return ""
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

func isIndex(p Pad) bool {
	_, ok := p.Index()
	return ok
}

func isFilterPad(p Pad) bool {
	index, ok := p.Index()
	return ok && index <= maxPad
}
