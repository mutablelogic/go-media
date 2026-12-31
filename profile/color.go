package profile

import (
	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hdr "github.com/mutablelogic/go-media/internal/hdr"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Color is how video's values are its colors, by FFmpeg's names. What's nil
// isn't known, and "unknown" says so.
type Color struct {
	ColorSpace     *string `json:"color_space,omitempty"`     // How YUV is made from RGB; "bt709", "bt2020nc"
	ColorRange     *string `json:"color_range,omitempty"`     // "tv" for limited, or "pc" for full
	ColorPrimaries *string `json:"color_primaries,omitempty"` // "bt709", "bt2020"
	ColorTransfer  *string `json:"color_transfer,omitempty"`  // "bt709", "smpte2084"
	ChromaLocation *string `json:"chroma_location,omitempty"` // "left", "topleft"

	// HDR10 metadata, as x264 and x265 take it. The display which the video was made
	// on is "G(x,y)B(x,y)R(x,y)WP(x,y)L(max,min)", in units of 0.00002 and, for its
	// luminance, 0.0001 cd/m2. The light level is that of the brightest pixel, and of
	// the brightest frame on average, in cd/m2.
	MasteringDisplay *string `json:"mastering_display,omitempty"`   // "G(8500,39850)B(6550,2300)R(35400,14600)WP(15635,16450)L(10000000,50)"
	ContentLight     *string `json:"content_light_level,omitempty"` // "1000,400"
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// NewColor returns the color of codec parameters, without what isn't known
func NewColor(par *ff.AVCodecParameters) Color {
	var c Color
	if v := par.ColorSpace(); v != ff.AVCOL_SPC_UNSPECIFIED {
		c.ColorSpace = colorName(ff.AVUtil_color_space_name(v))
	}
	if v := par.ColorRange(); v != ff.AVCOL_RANGE_UNSPECIFIED {
		c.ColorRange = colorName(ff.AVUtil_color_range_name(v))
	}
	if v := par.ColorPrimaries(); v != ff.AVCOL_PRI_UNSPECIFIED {
		c.ColorPrimaries = colorName(ff.AVUtil_color_primaries_name(v))
	}
	if v := par.ColorTransfer(); v != ff.AVCOL_TRC_UNSPECIFIED {
		c.ColorTransfer = colorName(ff.AVUtil_color_transfer_name(v))
	}
	if v := par.ChromaLocation(); v != ff.AVCHROMA_LOC_UNSPECIFIED {
		c.ChromaLocation = colorName(ff.AVUtil_chroma_location_name(v))
	}
	c.MasteringDisplay = colorName(hdr.FormatMasteringDisplay(par.MasteringDisplay()))
	c.ContentLight = colorName(hdr.FormatContentLight(par.ContentLight()))
	return c
}

// IsHDR returns whether the transfer is PQ, such as for HDR10, or HLG
func (c Color) IsHDR() bool {
	transfer := types.Value(c.ColorTransfer)
	return transfer == "smpte2084" || transfer == "arib-std-b67"
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// option returns the field for an option, or nil if it isn't one of color
func (c *Color) option(name string) **string {
	switch name {
	case OptionColorSpace:
		return &c.ColorSpace
	case OptionColorRange:
		return &c.ColorRange
	case OptionColorPrimaries:
		return &c.ColorPrimaries
	case OptionColorTransfer:
		return &c.ColorTransfer
	case OptionChromaLocation:
		return &c.ChromaLocation
	case OptionMasteringDisplay:
		return &c.MasteringDisplay
	case OptionContentLight:
		return &c.ContentLight
	}
	return nil
}

// set sets the color of codec parameters, which is unspecified when it's nil. They
// don't have the HDR10 metadata, which is only checked, as it needs memory.
func (c *Color) set(par *ff.AVCodecParameters) error {
	space, ok := ff.AVCOL_SPC_UNSPECIFIED, true
	if c.ColorSpace != nil {
		if space, ok = ff.AVUtil_color_space_from_name(*c.ColorSpace); !ok {
			return gomedia.ErrBadParameter.Withf("unknown color space %q", *c.ColorSpace)
		}
	}
	colorRange := ff.AVCOL_RANGE_UNSPECIFIED
	if c.ColorRange != nil {
		if colorRange, ok = ff.AVUtil_color_range_from_name(*c.ColorRange); !ok {
			return gomedia.ErrBadParameter.Withf("unknown color range %q", *c.ColorRange)
		}
	}
	primaries := ff.AVCOL_PRI_UNSPECIFIED
	if c.ColorPrimaries != nil {
		if primaries, ok = ff.AVUtil_color_primaries_from_name(*c.ColorPrimaries); !ok {
			return gomedia.ErrBadParameter.Withf("unknown color primaries %q", *c.ColorPrimaries)
		}
	}
	transfer := ff.AVCOL_TRC_UNSPECIFIED
	if c.ColorTransfer != nil {
		if transfer, ok = ff.AVUtil_color_transfer_from_name(*c.ColorTransfer); !ok {
			return gomedia.ErrBadParameter.Withf("unknown color transfer %q", *c.ColorTransfer)
		}
	}
	location := ff.AVCHROMA_LOC_UNSPECIFIED
	if c.ChromaLocation != nil {
		if location, ok = ff.AVUtil_chroma_location_from_name(*c.ChromaLocation); !ok {
			return gomedia.ErrBadParameter.Withf("unknown chroma location %q", *c.ChromaLocation)
		}
	}
	if c.MasteringDisplay != nil {
		if _, err := hdr.ParseMasteringDisplay(*c.MasteringDisplay); err != nil {
			return err
		}
	}
	if c.ContentLight != nil {
		if _, err := hdr.ParseContentLight(*c.ContentLight); err != nil {
			return err
		}
	}
	par.SetColorSpace(space)
	par.SetColorRange(colorRange)
	par.SetColorPrimaries(primaries)
	par.SetColorTransfer(transfer)
	par.SetChromaLocation(location)
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// colorName returns a name, or nil for a value which has none, or is reserved
func colorName(name string) *string {
	if name == "" || name == "reserved" {
		return nil
	}
	return types.Ptr(name)
}

func colorOptions() []Option {
	option := func(name, description string, fn func(int) string) Option {
		opt := Option{Name: name, Description: description, Type: "string"}

		// Some values have no name, before others which do, and FFmpeg's own, such
		// as "vlog", start at 256
		for _, base := range []int{0, 256} {
			for i := range 64 {
				if value := colorName(fn(base + i)); value != nil {
					opt.Const = append(opt.Const, OptionConst{Default: *value, Type: "string"})
				}
			}
		}
		return opt
	}
	return []Option{
		option(OptionColorSpace, "How YUV is made from RGB.", func(i int) string { return ff.AVUtil_color_space_name(ff.AVColorSpace(i)) }),
		option(OptionColorRange, "Whether the range is limited (tv) or full (pc).", func(i int) string { return ff.AVUtil_color_range_name(ff.AVColorRange(i)) }),
		option(OptionColorPrimaries, "The colors which red, green and blue are.", func(i int) string { return ff.AVUtil_color_primaries_name(ff.AVColorPrimaries(i)) }),
		option(OptionColorTransfer, "How values are brightness.", func(i int) string {
			return ff.AVUtil_color_transfer_name(ff.AVColorTransferCharacteristic(i))
		}),
		option(OptionChromaLocation, "Where chroma samples are.", func(i int) string { return ff.AVUtil_chroma_location_name(ff.AVChromaLocation(i)) }),
		{Name: OptionMasteringDisplay, Description: "The display which HDR10 video was made on.", Type: "string"},
		{Name: OptionContentLight, Description: "The most light of HDR10 video, of a pixel and of a frame on average.", Type: "string"},
	}
}
