package graph

import (
	"slices"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// sourceColor is the primaries and transfer of a source's frames
type sourceColor struct {
	primaries ff.AVColorPrimaries
	transfer  ff.AVColorTransferCharacteristic
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

var unknownColor = sourceColor{ff.AVCOL_PRI_UNSPECIFIED, ff.AVCOL_TRC_UNSPECIFIED}

// combineFilters are the filters whose frames are made from more than one
// input, or are any of them. Others with more than one, such as "overlay", have
// the primaries and transfer of one: see colorInput.
var combineFilters = []string{
	"freezeframes", "hstack", "interleave", "mergeplanes", "mix", "streamselect", "vstack", "xmedian", "xstack",
}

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
	color := s.colorSource(pad)
	if err := set(p.ColorPrimaries, profile.OptionColorPrimaries, ff.AVUtil_color_primaries_name(color.primaries)); err != nil {
		return err
	}
	return set(p.ColorTransfer, profile.OptionColorTransfer, ff.AVUtil_color_transfer_name(color.transfer))
}

// colorSource returns the primaries and transfer of a pad's frames, from the
// sources they're from, which are unspecified when a filter may change them, or
// combines inputs which aren't the same
func (s *state) colorSource(pad schema.Pad) sourceColor {
	index := slices.IndexFunc(s.schema.Links, func(link schema.Link) bool { return link.To == pad })
	if index < 0 {
		return unknownColor
	}
	from := s.schema.Links[index].From
	n := s.nodes[from.Node]
	if n.node.Type == schema.NodeSource {
		output, err := n.output(from)
		if err != nil || output.Type != schema.MediaVideo {
			return unknownColor
		}
		i, _ := output.Pad.Index()
		if stream := n.reader.Streams()[i]; stream != nil {
			par := stream.Par()
			return sourceColor{par.ColorPrimaries(), par.ColorTransfer()}
		}
		return unknownColor
	} else if changesColor(*n.node) {
		return unknownColor
	}
	if !slices.Contains(combineFilters, n.node.Filter) {
		output, _ := from.Index()
		return s.colorSource(schema.NewPad(from.Node, colorInput(*n.node, output)))
	}

	// Every input has to have the same
	result, first := unknownColor, true
	for _, link := range s.schema.Links {
		if link.To.Node != from.Node {
			continue
		}
		if color := s.colorSource(link.To); first {
			result, first = color, false
		} else if color != result {
			return unknownColor
		}
	}
	return result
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

// colorInput returns the input whose primaries and transfer an output of a
// filter has, which is the first for most
func colorInput(node schema.Node, output int) int {
	switch node.Filter {
	case "concat", "scale2ref":
		// Each output has those of the input with its index, which for concat is
		// in the first segment
		return output
	case "decimate", "fieldmatch":
		// The second input is the frames, when the first is only for matching
		opts, err := ResolveOptions(node)
		if err != nil {
			return 0
		}
		if slices.ContainsFunc(opts, func(opt schema.Option) bool {
			return opt.Name == "ppsrc" && !slices.Contains([]string{"0", "false", "no", "n", "disable", "disabled", "off"}, opt.Value)
		}) {
			return 1
		}
	}
	return 0
}
