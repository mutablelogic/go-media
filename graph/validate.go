package graph

import (
	"fmt"
	"slices"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Validate returns why the graph can't run, by node, or when it can, the
// format of each link's frames, as FFmpeg negotiated it, and the profile of
// each stream which is encoded. The error is the problems, and nil when there
// are none, or that the graph is running.
//
// Every input of a filter, every output of a filter, and every stream of a
// target's writer is linked: an output which isn't used ends with a
// "nullsink" or "anullsink" filter. When they are, the graph is built as it
// is to run, without reading its sources, or writing the files which filters
// such as "psnr" have, and the encoder is opened for each profile which came
// from the graph. A filter which reads a file of its own, such as "movie",
// opens it, and may read some of it, as adding the filter does. A source whose
// reader is being read is a problem.
//
// Frames are converted to the pixel or sample format of a target's profile, and
// to the color space and range which it sets.
// Its size, frame rate, sample rate and channel layout are those which the
// graph produces, or it's a problem.
func (g *Graph) Validate() (*schema.Validation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if err := g.checkRunning(); err != nil {
		return nil, err
	}
	v := new(schema.Validation)
	g.checkStructure(v)
	if len(v.Problems) == 0 {
		g.check(v)
	}
	return v, v.Err()
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// check builds the graph, without running it, and adds its problems, or its
// formats and profiles
func (s *state) check(v *schema.Validation) {
	// No frames pass through it, so it has one thread
	b := newBuild(s, 1, true, v)
	if b == nil {
		return
	}
	if b.checkEncoders(s, v); len(v.Problems) == 0 {
		v.Links = b.formats()
		b.eachTarget(s, func(pad schema.Pad, e *encoding) {
			v.Profiles = append(v.Profiles, e.schema(pad))
		})
	}
	b.release()
	b.close()
}

// checkStructure adds the pads which aren't linked, and have to be
func (s *state) checkStructure(v *schema.Validation) {
	if err := s.schema.Validate(); err != nil {
		v.Add("", err.Error())
		return
	}

	// An input and an output pad of a filter have the same name
	linkedFrom := func(pad schema.Pad) bool {
		return slices.ContainsFunc(s.schema.Links, func(l schema.Link) bool { return l.From == pad })
	}
	linkedTo := func(pad schema.Pad) bool {
		return slices.ContainsFunc(s.schema.Links, func(l schema.Link) bool { return l.To == pad })
	}
	ends := false // Whether there's somewhere for frames to go
	for _, n := range s.list() {
		name := n.node.Name
		switch n.node.Type {
		case schema.NodeTarget:
			ends = true
			if n.writer != nil && n.writer.Closed() {
				v.Add(name, "the writer is closed: remove the target, and add one with another writer")
				continue
			}
			if n.open && !slices.ContainsFunc(s.schema.Links, func(l schema.Link) bool { return l.To.Node == name }) {
				v.Add(name, "nothing is linked to the target")
			}
		case schema.NodeFilter:
			if len(n.outputs) == 0 {
				ends = true
			}
			for _, pad := range n.outputs {
				if !linkedFrom(pad.Pad) {
					v.Add(name, fmt.Sprintf("%s output %s isn't linked: link it to %q when it isn't used", pad.Type, pad.Pad.Pad, prefix(pad.Type)+"nullsink"))
				}
			}
		}
		for _, pad := range n.inputs {
			if !linkedTo(pad.Pad) {
				v.Add(name, fmt.Sprintf("%s input %s isn't linked", pad.Type, pad.Pad.Pad))
			}
		}
	}
	if !ends {
		v.Add("", "the graph has no target")
	}
}
