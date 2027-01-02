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

// Encoders returns the encoders for a codec, such as AV_CODEC_ID_H264, which take the
// frames of a type of device. There may be no such device here. As for Codecs, it doesn't
// have prores_ks_vulkan, which can crash.
func Encoders(id ff.AVCodecID, t Type) []*ff.AVCodec {
	var result []*ff.AVCodec
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if slices.Contains(skipped, codec.Name()) {
			continue
		}
		if codec.ID() == id && encoderFormat(codec, t) != ff.AV_PIX_FMT_NONE {
			result = append(result, codec)
		}
	}
	return result
}

// CodecTypes returns the types of device which an encoder or a decoder can use, in the
// order of Types. There may be no such device here.
func CodecTypes(codec *ff.AVCodec) []Type {
	if codec == nil || ff.AVCodec_get_hw_config(codec, 0) == nil {
		return nil
	}
	method := ff.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX
	if codec.IsEncoder() {
		method = ff.AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX
	}
	var result []Type
	for _, t := range Types() {
		if codecFormat(codec, ff.AVHWDeviceType(t), method) != ff.AV_PIX_FMT_NONE {
			result = append(result, t)
		}
	}
	return result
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
