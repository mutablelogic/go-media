package ffmpeg

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavutil
#include <errno.h>
#include <libavutil/error.h>
#include <libavutil/hwcontext.h>
#include <libavutil/pixdesc.h>

#ifdef __APPLE__
#include <libavutil/hwcontext_videotoolbox.h>

// go_hw_range returns where the range of a pool is, or NULL when its frames don't have one
static enum AVColorRange *go_hw_range(AVHWFramesContext *ctx) {
	const AVPixFmtDescriptor *desc = av_pix_fmt_desc_get(ctx->sw_format);
	if (ctx->device_ctx->type != AV_HWDEVICE_TYPE_VIDEOTOOLBOX || desc == NULL || (desc->flags & AV_PIX_FMT_FLAG_RGB)) {
		return NULL;
	}
	return &((AVVTFramesContext *)ctx->hwctx)->color_range;
}

static int go_hw_has_range(AVHWFramesContext *ctx, enum AVColorRange range) {
	return av_map_videotoolbox_format_from_pixfmt2(ctx->sw_format, range == AVCOL_RANGE_JPEG) != 0;
}
#else
static enum AVColorRange *go_hw_range(AVHWFramesContext *ctx) {
	return NULL;
}

static int go_hw_has_range(AVHWFramesContext *ctx, enum AVColorRange range) {
	return 1;
}
#endif

static enum AVColorRange go_hw_get_color_range(AVHWFramesContext *ctx) {
	enum AVColorRange *range = go_hw_range(ctx);
	if (range == NULL) {
		return AVCOL_RANGE_UNSPECIFIED;
	}
	// It's limited unless it says otherwise
	return *range == AVCOL_RANGE_JPEG ? AVCOL_RANGE_JPEG : AVCOL_RANGE_MPEG;
}

static int go_hw_set_color_range(AVHWFramesContext *ctx, enum AVColorRange range) {
	enum AVColorRange *dst = go_hw_range(ctx);
	if (dst == NULL || range == AVCOL_RANGE_UNSPECIFIED) {
		return 0;
	} else if (!go_hw_has_range(ctx, range)) {
		return AVERROR(ENOSYS);
	}
	*dst = range;
	return 0;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// AVHWFramesContext

// ColorRange returns the range which every frame of the pool has, or
// AVCOL_RANGE_UNSPECIFIED when each frame can have its own. Only VideoToolbox's have one,
// as it's part of their format there, other than for RGB.
func (ctx *AVHWFramesContext) ColorRange() AVColorRange {
	return AVColorRange(C.go_hw_get_color_range((*C.AVHWFramesContext)(ctx)))
}

// SetColorRange sets the range which every frame of the pool has, after its software
// format, and before AVUtil_hwframe_ctx_init. It does nothing when each can have its own.
// The error is ENOSYS when the device has no such frames.
func (ctx *AVHWFramesContext) SetColorRange(range_ AVColorRange) error {
	if ret := C.go_hw_set_color_range((*C.AVHWFramesContext)(ctx), C.enum_AVColorRange(range_)); ret < 0 {
		return AVError(ret)
	}
	return nil
}
