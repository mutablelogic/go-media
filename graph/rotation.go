package graph

import (
	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// addUpright adds the filters after a buffer source which turn its frames to be
// as they're displayed, when they're stored turned or mirrored
func (b *build) addUpright(n *Node, pad Pad, source *ff.AVFilterContext) error {
	if n.stored || pad.Type != schema.MediaVideo {
		return nil
	}
	index, _ := pad.Pad.Index()
	for _, filter := range uprightFilters(n.reader.Mirrored(index), n.reader.Rotation(index)) {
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

// uprightFilters returns the filters, with their arguments, which mirror a picture left
// to right, and then rotate it clockwise by a quarter turn or more, the same ones as
// FFmpeg's command line
func uprightFilters(mirrored bool, rotation int) []schema.Option {
	hflip, vflip := schema.Opt("hflip", ""), schema.Opt("vflip", "")
	switch {
	case rotation == 90 && mirrored:
		return []schema.Option{schema.Opt("transpose", "clock_flip")}
	case rotation == 90:
		return []schema.Option{schema.Opt("transpose", "clock")}
	case rotation == 180 && mirrored:
		// It makes frames whose rows are stored backwards, unless it's after
		// a filter which allocates them, so they're copied
		return []schema.Option{vflip, schema.Opt("copy", "")}
	case rotation == 180:
		return []schema.Option{hflip, vflip}
	case rotation == 270 && mirrored:
		return []schema.Option{schema.Opt("transpose", "cclock_flip")}
	case rotation == 270:
		return []schema.Option{schema.Opt("transpose", "cclock")}
	case mirrored:
		return []schema.Option{hflip}
	}
	return nil
}
