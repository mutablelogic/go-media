package profile

import (
	// Packages
	gomedia "github.com/mutablelogic/go-media"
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
	}
	return nil
}

// set sets the color of codec parameters, which is unspecified when it's nil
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
	par.SetColorSpace(space)
	par.SetColorRange(colorRange)
	par.SetColorPrimaries(primaries)
	par.SetColorTransfer(transfer)
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// colorFromPar returns the color of codec parameters, without what isn't known
func colorFromPar(par *ff.AVCodecParameters) Color {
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
	return c
}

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
	}
}
