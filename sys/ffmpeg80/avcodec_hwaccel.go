package ffmpeg

import (
	"encoding/json"
	"fmt"
	"strings"
	"syscall"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavcodec libavutil
#include <libavcodec/avcodec.h>
#include <libavutil/hwcontext.h>
#include <libavutil/pixdesc.h>
#include <stdint.h>

// The format a decoder should choose, and whether it's required, are in the
// context's opaque field, which a decoder's threads have a copy of
#define GO_HW_FORMAT_REQUIRED ((intptr_t)1 << 30)

// go_hw_get_format chooses the format, when the decoder offers it. FFmpeg calls it
// again without the format when the hardware can't decode the stream after all.
static enum AVPixelFormat go_hw_get_format(AVCodecContext *ctx, const enum AVPixelFormat *formats) {
	intptr_t opaque = (intptr_t)ctx->opaque;
	enum AVPixelFormat format = (enum AVPixelFormat)(opaque & ~GO_HW_FORMAT_REQUIRED);
	for (const enum AVPixelFormat *f = formats; *f != AV_PIX_FMT_NONE; f++) {
		if (*f == format) {
			return format;
		}
	}
	if (opaque & GO_HW_FORMAT_REQUIRED) {
		return AV_PIX_FMT_NONE;
	}
	for (const enum AVPixelFormat *f = formats; *f != AV_PIX_FMT_NONE; f++) {
		const AVPixFmtDescriptor *desc = av_pix_fmt_desc_get(*f);
		if (desc != NULL && !(desc->flags & AV_PIX_FMT_FLAG_HWACCEL)) {
			return *f;
		}
	}
	return AV_PIX_FMT_NONE;
}

static void go_hw_set_format(AVCodecContext *ctx, enum AVPixelFormat format, int required) {
	if (format == AV_PIX_FMT_NONE) {
		ctx->opaque = NULL;
		ctx->get_format = avcodec_default_get_format;
		return;
	}
	ctx->opaque = (void *)((intptr_t)format | (required ? GO_HW_FORMAT_REQUIRED : 0));
	ctx->get_format = go_hw_get_format;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	AVCodecHWConfig       C.AVCodecHWConfig
	AVCodecHWConfigMethod C.int
)

////////////////////////////////////////////////////////////////////////////////
// CONSTANTS

const (
	AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX AVCodecHWConfigMethod = C.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX // With SetHWDeviceContext
	AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX AVCodecHWConfigMethod = C.AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX // With SetHWFramesContext
	AV_CODEC_HW_CONFIG_METHOD_INTERNAL      AVCodecHWConfigMethod = C.AV_CODEC_HW_CONFIG_METHOD_INTERNAL      // By the codec itself
	AV_CODEC_HW_CONFIG_METHOD_AD_HOC        AVCodecHWConfigMethod = C.AV_CODEC_HW_CONFIG_METHOD_AD_HOC        // In a way of the codec's own
)

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (c *AVCodecHWConfig) MarshalJSON() ([]byte, error) {
	type j struct {
		PixFmt     AVPixelFormat         `json:"pix_fmt"`
		Methods    AVCodecHWConfigMethod `json:"methods"`
		DeviceType AVHWDeviceType        `json:"device_type"`
	}
	if c == nil {
		return json.Marshal(nil)
	}
	return json.Marshal(j{PixFmt: c.PixFmt(), Methods: c.Methods(), DeviceType: c.DeviceType()})
}

func (c *AVCodecHWConfig) String() string {
	return marshalToString(c)
}

func (m AVCodecHWConfigMethod) MarshalJSON() ([]byte, error) {
	return json.Marshal(m.String())
}

func (m AVCodecHWConfigMethod) String() string {
	var names []string
	for flag := AVCodecHWConfigMethod(1); flag > 0 && flag <= m; flag <<= 1 {
		if m.Is(flag) {
			names = append(names, flag.FlagString())
		}
	}
	return strings.Join(names, "|")
}

func (m AVCodecHWConfigMethod) FlagString() string {
	switch m {
	case AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX:
		return "AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX"
	case AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX:
		return "AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX"
	case AV_CODEC_HW_CONFIG_METHOD_INTERNAL:
		return "AV_CODEC_HW_CONFIG_METHOD_INTERNAL"
	case AV_CODEC_HW_CONFIG_METHOD_AD_HOC:
		return "AV_CODEC_HW_CONFIG_METHOD_AD_HOC"
	default:
		return fmt.Sprintf("AVCodecHWConfigMethod(0x%08X)", uint32(m))
	}
}

////////////////////////////////////////////////////////////////////////////////
// AVCodecHWConfig

// AVCodec_get_hw_config returns one of the ways a codec can use hardware, counting
// from zero, or nil after the last
func AVCodec_get_hw_config(codec *AVCodec, index int) *AVCodecHWConfig {
	return (*AVCodecHWConfig)(C.avcodec_get_hw_config((*C.AVCodec)(codec), C.int(index)))
}

// PixFmt returns the hardware pixel format which a decoder decodes to, or a format
// which an encoder takes: AV_PIX_FMT_NONE is any which it supports
func (c *AVCodecHWConfig) PixFmt() AVPixelFormat {
	return AVPixelFormat(c.pix_fmt)
}

// Methods returns how the codec is set up to use the hardware
func (c *AVCodecHWConfig) Methods() AVCodecHWConfigMethod {
	return AVCodecHWConfigMethod(c.methods)
}

// DeviceType returns the type of the device, for the methods which need a device or
// frames context
func (c *AVCodecHWConfig) DeviceType() AVHWDeviceType {
	return AVHWDeviceType(c.device_type)
}

// Is returns whether the methods include another
func (m AVCodecHWConfigMethod) Is(method AVCodecHWConfigMethod) bool {
	return m&method == method
}

////////////////////////////////////////////////////////////////////////////////
// AVCodec

// WrapperName returns the name of what a codec wraps, such as "nvenc" or "libx264", or an
// empty string when it's FFmpeg's own or doesn't say, as h264_videotoolbox doesn't
func (c *AVCodec) WrapperName() string {
	return C.GoString(c.wrapper_name)
}

////////////////////////////////////////////////////////////////////////////////
// AVCodecContext

// HWDeviceContext returns the device which the codec uses, or nil. It's owned by the
// codec.
func (ctx *AVCodecContext) HWDeviceContext() *AVBufferRef {
	return (*AVBufferRef)(ctx.hw_device_ctx)
}

// SetHWDeviceContext sets the device which the codec uses, or none when it's nil,
// before the codec is opened. The codec has its own reference to it. A decoder then
// decodes on the device when it can: SetHWFormat says what to do when it can't.
func (ctx *AVCodecContext) SetHWDeviceContext(device *AVBufferRef) error {
	return hwSetRef(&ctx.hw_device_ctx, device)
}

// HWFramesContext returns the pool of frames which the codec uses, or nil. It's owned
// by the codec.
func (ctx *AVCodecContext) HWFramesContext() *AVBufferRef {
	return (*AVBufferRef)(ctx.hw_frames_ctx)
}

// SetHWFramesContext sets the pool which the frames an encoder is given are from, or
// none when it's nil, before the encoder is opened. The codec has its own reference
// to it.
func (ctx *AVCodecContext) SetHWFramesContext(frames *AVBufferRef) error {
	return hwSetRef(&ctx.hw_frames_ctx, frames)
}

// SetHWFormat sets the hardware pixel format which a decoder should decode to, before
// it's opened: see AVCodec_get_hw_config. When the decoder can't, it decodes in software,
// unless the format is required. Then it's an error here for a decoder which never
// decodes to the format, such as libdav1d, or otherwise when it decodes.
// AV_PIX_FMT_NONE leaves the choice to FFmpeg. It uses the codec's opaque field.
func (ctx *AVCodecContext) SetHWFormat(format AVPixelFormat, required bool) error {
	if required && format != AV_PIX_FMT_NONE && !hwHasFormat(ctx.Codec(), format) {
		return AVError(-C.int(syscall.ENOSYS))
	}
	C.go_hw_set_format((*C.AVCodecContext)(ctx), C.enum_AVPixelFormat(format), boolToInt(required))
	return nil
}

// SoftwarePixFmt returns the format of the data in a decoder's frames, when they're on
// a device
func (ctx *AVCodecContext) SoftwarePixFmt() AVPixelFormat {
	return AVPixelFormat(ctx.sw_pix_fmt)
}

// SetExtraHWFrames sets how many frames of a decoder are kept at once, beyond those the
// decoder needs, before it's opened, as some devices have a fixed number of them
func (ctx *AVCodecContext) SetExtraHWFrames(frames int) {
	ctx.extra_hw_frames = C.int(frames)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// hwHasFormat returns whether a codec has a way to use hardware with a pixel format
func hwHasFormat(codec *AVCodec, format AVPixelFormat) bool {
	if codec == nil {
		return false
	}
	for i := 0; ; i++ {
		if config := AVCodec_get_hw_config(codec, i); config == nil {
			return false
		} else if config.PixFmt() == format {
			return true
		}
	}
}

// hwSetRef replaces a reference with a new one to a buffer, or with none
func hwSetRef(dst **C.AVBufferRef, src *AVBufferRef) error {
	ref := AVUtil_buffer_ref(src)
	if src != nil && ref == nil {
		return AVError(-C.int(syscall.ENOMEM))
	}
	AVUtil_buffer_unref((*AVBufferRef)(*dst))
	*dst = (*C.AVBufferRef)(ref)
	return nil
}
