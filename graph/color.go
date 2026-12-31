package graph

import (
	"slices"

	// Packages
	schema "github.com/mutablelogic/go-media/graph/schema"
	types "github.com/mutablelogic/go-media/internal/types"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// sourceColor is what a source's frames have of their color which isn't on a filter's
// link. It's empty for what isn't known.
type sourceColor struct {
	primaries string
	transfer  string
	location  string // Of chroma samples
	mastering string // The HDR10 metadata, as profile.Color has it
	light     string
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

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

// lightFilters are the filters which may change how bright their frames are, and don't
// say so with another transfer, so that the HDR10 metadata isn't of them. FFmpeg
// removes it from the frames too.
var lightFilters = []string{"haldclut", "lut", "lut1d", "lut2", "lut3d", "lutrgb", "lutyuv", "negate", "sidedata", "tlut2"}

// locationFilters are the filters which may change where chroma samples are, with the
// options which do
var locationFilters = map[string][]string{
	"scale":     {"in_chroma_loc", "out_chroma_loc"},
	"scale2ref": {"in_chroma_loc", "out_chroma_loc"},
	"setparams": {"chroma_location"},
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// completeColor sets the color which a video profile doesn't, for a target's
// pad: its space and range from a buffer sink which is configured, and the rest
// from the source of the frames. FFmpeg has that only on the frames, which an
// encoder is opened before.
func (s *state) completeColor(pad schema.Pad, p *profile.VideoProfile, sink *ff.AVFilterContext) error {
	set := func(value *string, option, name string) error {
		if value != nil || name == "" || name == "unknown" || name == "unspecified" || name == "reserved" {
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
	if err := set(p.ColorPrimaries, profile.OptionColorPrimaries, color.primaries); err != nil {
		return err
	} else if err := set(p.ColorTransfer, profile.OptionColorTransfer, color.transfer); err != nil {
		return err
	}

	// It's only for 4:2:0
	if desc := ff.AVUtil_get_pix_fmt_desc(link.PixelFormat()); desc != nil && desc.Log2ChromaW() == 1 && desc.Log2ChromaH() == 1 {
		if err := set(p.ChromaLocation, profile.OptionChromaLocation, color.location); err != nil {
			return err
		}
	}

	// It's of the source's brightness, which the profile may say isn't the target's
	if types.Value(p.ColorTransfer) != color.transfer {
		return nil
	} else if err := set(p.MasteringDisplay, profile.OptionMasteringDisplay, color.mastering); err != nil {
		return err
	}
	return set(p.ContentLight, profile.OptionContentLight, color.light)
}

// colorSource returns the color of a pad's frames, from the sources they're from,
// without what a filter may change, or combines from inputs which aren't the same
func (s *state) colorSource(pad schema.Pad) sourceColor {
	index := slices.IndexFunc(s.schema.Links, func(link schema.Link) bool { return link.To == pad })
	if index < 0 {
		return sourceColor{}
	}
	from := s.schema.Links[index].From
	n := s.nodes[from.Node]
	if n.node.Type == schema.NodeSource {
		output, err := n.output(from)
		if err != nil || output.Type != schema.MediaVideo {
			return sourceColor{}
		}
		i, _ := output.Pad.Index()
		color := n.reader.Color(i)
		return sourceColor{
			primaries: types.Value(color.ColorPrimaries),
			transfer:  types.Value(color.ColorTransfer),
			location:  types.Value(color.ChromaLocation),
			mastering: types.Value(color.MasteringDisplay),
			light:     types.Value(color.ContentLight),
		}
	} else if changesColor(*n.node) {
		return sourceColor{}
	}
	color := s.inputColor(n, from)
	if slices.Contains(lightFilters, n.node.Filter) {
		color.mastering, color.light = "", ""
	}
	if names, exists := locationFilters[n.node.Filter]; exists && setsOption(*n.node, names) {
		color.location = ""
	}
	return color
}

// inputColor returns the color of the inputs which a filter's output is from
func (s *state) inputColor(n *Node, from schema.Pad) sourceColor {
	if !slices.Contains(combineFilters, n.node.Filter) {
		output, _ := from.Index()
		return s.colorSource(schema.NewPad(from.Node, colorInput(*n.node, output)))
	}

	// Every input has to have the same
	var result sourceColor
	first := true
	for _, link := range s.schema.Links {
		if link.To.Node != from.Node {
			continue
		}
		if color := s.colorSource(link.To); first {
			result, first = color, false
		} else if color.primaries != result.primaries || color.transfer != result.transfer {
			return sourceColor{}
		} else {
			if color.mastering != result.mastering || color.light != result.light {
				result.mastering, result.light = "", ""
			}
			if color.location != result.location {
				result.location = ""
			}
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
	return setsOption(node, names)
}

// setsOption returns whether a filter has any of some options, or may have
func setsOption(node schema.Node, names []string) bool {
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
