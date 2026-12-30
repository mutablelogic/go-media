package graph

import (
	"slices"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// colorFilters are the filters which may change the primaries or transfer of
// their frames, with the options which do, or none when it's always
var colorFilters = map[string][]string{
	"colorspace":     nil,
	"grayworld":      nil,
	"iccdetect":      nil,
	"lcevc":          nil,
	"libplacebo":     nil,
	"scale":          {"in_primaries", "out_primaries", "in_transfer", "out_transfer"},
	"scale2ref":      {"in_primaries", "out_primaries", "in_transfer", "out_transfer"},
	"scale_vaapi":    nil,
	"scale_vt":       nil,
	"setparams":      {"color_primaries", "color_trc"},
	"tonemap":        nil,
	"tonemap_opencl": nil,
	"tonemap_vaapi":  nil,
	"vpp_amf":        nil,
	"vpp_qsv":        nil,
	"zscale":         nil,
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// completeColor sets the color which a video profile doesn't, for a target's
// pad: its space and range from a buffer sink which is configured, and its
// primaries and transfer from the source of the frames. FFmpeg has those only
// on the frames, which an encoder is opened before.
func (s *state) completeColor(pad schema.Pad, p *profile.VideoProfile, sink *ff.AVFilterContext) error {
	set := func(value *string, option, name string) error {
		if value != nil || name == "" || name == "unknown" || name == "reserved" {
			return nil
		}
		return p.Set(option, name)
	}
	link := sink.InputLink(0)
	if err := set(p.ColorSpace, profile.OptionColorSpace, ff.AVUtil_color_space_name(link.ColorSpace())); err != nil {
		return err
	} else if err := set(p.ColorRange, profile.OptionColorRange, ff.AVUtil_color_range_name(link.ColorRange())); err != nil {
		return err
	}
	par := s.colorSource(pad)
	if par == nil {
		return nil
	}
	if err := set(p.ColorPrimaries, profile.OptionColorPrimaries, ff.AVUtil_color_primaries_name(par.ColorPrimaries())); err != nil {
		return err
	}
	return set(p.ColorTransfer, profile.OptionColorTransfer, ff.AVUtil_color_transfer_name(par.ColorTransfer()))
}

// colorSource returns the parameters of the stream which a pad's frames have
// the primaries and transfer of, or nil when they're from a filter. A filter
// with more than one input has those of its first, as "overlay" does.
func (s *state) colorSource(pad schema.Pad) *ff.AVCodecParameters {
	for range len(s.nodes) {
		index := slices.IndexFunc(s.schema.Links, func(link schema.Link) bool { return link.To == pad })
		if index < 0 {
			return nil
		}
		from := s.schema.Links[index].From
		n := s.nodes[from.Node]
		if n.node.Type == schema.NodeSource {
			output, err := n.output(from)
			if err != nil || output.Type != schema.MediaVideo {
				return nil
			}
			i, _ := output.Pad.Index()
			if stream := n.reader.Streams()[i]; stream != nil {
				return stream.Par()
			}
			return nil
		} else if changesColor(*n.node) {
			return nil
		}
		pad = schema.NewPad(from.Node, 0)
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// changesColor returns whether a filter may change the primaries or transfer
// of its frames
func changesColor(node schema.Node) bool {
	names, exists := colorFilters[node.Filter]
	if !exists || len(names) == 0 {
		return exists
	}
	opts, err := ResolveOptions(node)
	return err != nil || slices.ContainsFunc(opts, func(opt schema.Option) bool { return slices.Contains(names, opt.Name) })
}
