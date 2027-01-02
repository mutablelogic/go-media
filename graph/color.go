package graph

import (
	"slices"
	"strconv"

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
	"scale_vaapi":    {"out_color_primaries", "out_color_transfer"},
	"scale_vt":       {"color_primaries", "color_transfer"},
	"setparams":      {"color_primaries", "color_trc"},
	"tonemap":        nil,
	"tonemap_opencl": nil,
	"tonemap_vaapi":  nil,
	"vpp_amf":        nil,
	"vpp_qsv":        nil,
	"zscale":         nil,
}

// lightFilters are the filters which don't make their frames brighter, so that the
// HDR10 metadata is still true of them. It's left out after any other, as FFmpeg
// doesn't say, and a display may clip video which is brighter than its metadata.
var lightFilters = []string{
	// The same pictures, or some of them
	"blackdetect", "blackframe", "copy", "cropdetect", "decimate", "field", "fieldhint", "fieldmatch", "fieldorder",
	"format", "fps", "framestep", "freezedetect", "freezeframes", "hwdownload", "hwmap", "hwupload", "idet",
	"interleave", "interlace", "loop", "metadata", "mpdecimate", "noformat", "null", "perms", "pullup", "random",
	"realtime", "reverse", "scdet", "segment", "select", "sendcmd", "separatefields", "setdar", "setfield",
	"setparams", "setpts", "setsar", "settb", "showinfo", "shuffleframes", "split", "streamselect", "telecine",
	"tinterlace", "trim", "vfrdet", "weave", "doubleweave", "zmq",
	// Turned, moved, or another size
	"crop", "fillborders", "hflip", "hstack", "pad", "rotate", "scale", "scale2ref", "scroll", "tile", "tpad",
	"scale_cuda", "scale_qsv", "scale_vaapi", "scale_vt", "scale_vulkan", "transpose_vaapi", "transpose_vt",
	"transpose_vulkan", "flip_vulkan", "hflip_vulkan", "vflip_vulkan", "transpose", "untile", "vflip", "vstack", "xstack", "zoompan",
	// Made from the same pictures
	"atadenoise", "bwdif", "concat", "deband", "deblock", "delogo", "deshake", "estdif", "fade", "framerate",
	"gradfun", "hqdn3d", "minterpolate", "nlmeans", "nnedi", "vaguedenoiser", "vidstabdetect", "vidstabtransform",
	"w3fdif", "xfade", "yadif",
	// With something drawn on them
	"ass", "drawbox", "drawgrid", "drawtext", "overlay", "subtitles",
}

// locationFilters are the filters which may change where chroma samples are, with the
// options which do, or none when it's always
var locationFilters = map[string][]string{
	"flip_vulkan":      nil,
	"hflip":            nil,
	"hflip_vulkan":     nil,
	"lenscorrection":   nil,
	"perspective":      nil,
	"rotate":           nil,
	"scale":            {"in_chroma_loc", "out_chroma_loc"},
	"scale2ref":        {"in_chroma_loc", "out_chroma_loc"},
	"scale_vaapi":      {"out_chroma_location"},
	"scale_vulkan":     {"format"},
	"setparams":        {"chroma_location"},
	"shear":            nil,
	"transpose":        nil,
	"transpose_cuda":   nil,
	"transpose_npp":    nil,
	"transpose_opencl": nil,
	"transpose_vaapi":  nil,
	"transpose_vt":     nil,
	"transpose_vulkan": nil,
	"v360":             nil,
	"vflip":            nil,
	"vflip_vulkan":     nil,
	"vidstabtransform": nil,
	"zoompan":          nil,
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
	if desc := ff.AVUtil_get_pix_fmt_desc(softwareFormat(link)); desc != nil && desc.Log2ChromaW() == 1 && desc.Log2ChromaH() == 1 {
		if err := set(p.ChromaLocation, profile.OptionChromaLocation, color.location); err != nil {
			return err
		}
	}

	// It's of the source's brightness, which the profile may say isn't the target's. It
	// may also say what the source's is, when that isn't known.
	if types.Value(p.ColorTransfer) != color.transfer && !(color.transfer == "" && p.IsHDR()) {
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
		if !n.stored && len(uprightFilters(n.reader.Mirrored(i), n.reader.Rotation(i))) > 0 {
			color.ChromaLocation = nil
		}
		return sourceColor{
			primaries: types.Value(color.ColorPrimaries),
			transfer:  types.Value(color.ColorTransfer),
			location:  types.Value(color.ChromaLocation),
			mastering: types.Value(color.MasteringDisplay),
			light:     types.Value(color.ContentLight),
		}
	} else if mayChange(*n.node, colorFilters) {
		return sourceColor{}
	}
	color := s.inputColor(n, from)
	if !slices.Contains(lightFilters, n.node.Filter) {
		color.mastering, color.light = "", ""
	}
	if mayChange(*n.node, locationFilters) {
		color.location = ""
	}
	return color
}

// inputColor returns the color of the inputs which a filter's output is from
func (s *state) inputColor(n *Node, from schema.Pad) sourceColor {
	if !slices.Contains(combineFilters, n.node.Filter) {
		output, _ := from.Index()
		result := s.colorSource(schema.NewPad(from.Node, colorInput(*n.node, output)))
		for _, link := range s.schema.Links {
			if link.To.Node == from.Node && follows(*n.node, link.To, output) {
				result.common(s.colorSource(link.To))
			}
		}
		return result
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
			result.common(color)
		}
	}
	return result
}

// common removes the HDR10 metadata and chroma location which another doesn't have
func (c *sourceColor) common(other sourceColor) {
	if c.mastering != other.mastering || c.light != other.light {
		c.mastering, c.light = "", ""
	}
	if c.location != other.location {
		c.location = ""
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// follows returns whether an output of a filter has the frames of an input after, or
// mixed with, those of another
func follows(node schema.Node, input schema.Pad, output int) bool {
	switch node.Filter {
	case "xfade":
		return true
	case "concat":
		// The inputs are the video, and then the audio, of each segment
		index, _ := input.Index()
		segment := max(1, intOption(node, "v", 1)+intOption(node, "a", 0))
		return index%segment == output
	}
	return false
}

// intOption returns the value of a filter's option, or another when it isn't set
func intOption(node schema.Node, name string, value int) int {
	opts, err := ResolveOptions(node)
	if err != nil {
		return value
	}
	for _, opt := range opts {
		if opt.Name == name {
			if v, err := strconv.Atoi(opt.Value); err == nil {
				value = v
			}
		}
	}
	return value
}

// mayChange returns whether a filter is one of some, and has any of its options, when
// it only counts with those
func mayChange(node schema.Node, filters map[string][]string) bool {
	names, exists := filters[node.Filter]
	return exists && (len(names) == 0 || setsOption(node, names))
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
