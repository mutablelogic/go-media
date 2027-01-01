package hardware

import (
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Encoder returns the pixel format of the device's frames when an encoder takes them, for
// the bindings, or AV_PIX_FMT_NONE. The device itself may not be able to encode with it,
// or not every size and format.
func (d *Device) Encoder(codec *ff.AVCodec) ff.AVPixelFormat {
	return encoderFormat(codec, d.info.Type)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC FUNCTIONS

// DefaultEncoder is Default for a device of a type whose frames an encoder takes, such as
// VAAPI for "h264_vaapi". The error is ErrNotFound when there's none.
func DefaultEncoder(codec *ff.AVCodec) (*Device, error) {
	if codec == nil || !codec.IsEncoder() {
		return nil, gomedia.ErrBadParameter.With("missing encoder")
	}
	t := slices.DeleteFunc(defaults(), func(t Type) bool {
		return encoderFormat(codec, t) == ff.AV_PIX_FMT_NONE
	})
	if len(t) == 0 {
		return nil, gomedia.ErrNotFound.Withf("FFmpeg isn't built with any type of device whose frames %v takes", codec.Name())
	}
	return first(t, Open)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// encoderFormat returns the format of the frames on a type of device which an encoder
// takes, or AV_PIX_FMT_NONE
func encoderFormat(codec *ff.AVCodec, t Type) ff.AVPixelFormat {
	if codec == nil || !codec.IsEncoder() {
		return ff.AV_PIX_FMT_NONE
	}
	return codecFormat(codec, ff.AVHWDeviceType(t), ff.AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX)
}
