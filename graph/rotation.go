package graph

import (
	"math"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// addUpright adds the filters after a buffer source which turn its frames to be
// as they're displayed, when its stream's display matrix says that they're
// stored turned or mirrored. The graph is built before any frame is decoded, so
// a matrix which only the frames have isn't applied.
func (b *build) addUpright(n *Node, pad Pad, source *ff.AVFilterContext) error {
	if n.stored || pad.Type != schema.MediaVideo {
		return nil
	}
	index, _ := pad.Pad.Index()
	matrix, ok := n.reader.Streams()[index].Par().DisplayMatrix()
	if !ok {
		return nil
	}
	for _, filter := range uprightFilters(matrix) {
		ctx, err := b.alloc(b.graph, n.node.Name, filter.Name, pad.Pad.String()+":"+filter.Name)
		if err != nil {
			return err
		} else if err := ff.AVFilterContext_init_str(ctx, filter.Value); err != nil {
			return err
		} else if err := ff.AVFilterContext_link(source, 0, ctx, 0); err != nil {
			return err
		}
		b.upright[pad.Pad], source = ctx, ctx
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// uprightFilters returns the filters, with their arguments, which make a
// picture as a display matrix displays it, the same ones as FFmpeg's command
// line: there are none when it's as it's stored, or turned by an angle which isn't
// within a degree of a quarter turn
func uprightFilters(matrix [9]int32) []schema.Option {
	// A pixel at x, y is displayed at ax+cy, bx+dy
	a, b, c, d := float64(matrix[0]), float64(matrix[1]), float64(matrix[3]), float64(matrix[4])
	along, across := min(math.Abs(a), math.Abs(d)), min(math.Abs(b), math.Abs(c))
	near := math.Tan(math.Pi / 180)
	switch {
	case along > 0 && max(math.Abs(b), math.Abs(c)) <= along*near:
		hflip, vflip := schema.Opt("hflip", ""), schema.Opt("vflip", "")
		switch {
		case a < 0 && d < 0:
			return []schema.Option{hflip, vflip}
		case a < 0:
			return []schema.Option{hflip}
		case d < 0:
			// It makes frames whose rows are stored backwards, unless it's after
			// a filter which allocates them, so they're copied
			return []schema.Option{vflip, schema.Opt("copy", "")}
		}
		return nil
	case across > 0 && max(math.Abs(a), math.Abs(d)) <= across*near:
		dir := "clock"
		switch {
		case b > 0 && c > 0:
			dir = "cclock_flip"
		case b < 0 && c > 0:
			dir = "cclock"
		case b < 0 && c < 0:
			dir = "clock_flip"
		}
		return []schema.Option{schema.Opt("transpose", dir)}
	}
	return nil
}
