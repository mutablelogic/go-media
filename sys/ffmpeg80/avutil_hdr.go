package ffmpeg

import (
	"syscall"
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavcodec libavutil
#include <errno.h>
#include <libavcodec/avcodec.h>
#include <libavutil/frame.h>
#include <libavutil/mastering_display_metadata.h>
#include <string.h>

// go_frame_side_data copies the start of a frame's side data, and returns zero when
// it has none
static int go_frame_side_data(const AVFrame *frame, enum AVFrameSideDataType type, void *dst, size_t size) {
	const AVFrameSideData *sd = av_frame_get_side_data(frame, type);
	if (sd == NULL || sd->size < size) {
		return 0;
	}
	memcpy(dst, sd->data, size);
	return 1;
}

// go_par_side_data copies the start of the side data of codec parameters, and
// returns zero when they have none
static int go_par_side_data(const AVCodecParameters *par, enum AVPacketSideDataType type, void *dst, size_t size) {
	const AVPacketSideData *sd = av_packet_side_data_get(par->coded_side_data, par->nb_coded_side_data, type);
	if (sd == NULL || sd->size < size) {
		return 0;
	}
	memcpy(dst, sd->data, size);
	return 1;
}

// go_encoder_side_data gives an encoder which isn't open a copy of side data
static int go_encoder_side_data(AVCodecContext *ctx, enum AVFrameSideDataType type, const void *src, size_t size) {
	AVFrameSideData *sd = av_frame_side_data_new(&ctx->decoded_side_data, &ctx->nb_decoded_side_data, type, size, AV_FRAME_SIDE_DATA_FLAG_UNIQUE);
	if (sd == NULL) {
		return AVERROR(ENOMEM);
	}
	memcpy(sd->data, src, size);
	return 0;
}
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	AVMasteringDisplayMetadata C.AVMasteringDisplayMetadata
	AVContentLightMetadata     C.AVContentLightMetadata
)

////////////////////////////////////////////////////////////////////////////////
// AVMasteringDisplayMetadata

// Primaries returns the x and y of red, green and blue, and of the white point, or
// false when they aren't known
func (m *AVMasteringDisplayMetadata) Primaries() (rgb [3][2]AVRational, white [2]AVRational, ok bool) {
	for i := range rgb {
		for j := range rgb[i] {
			rgb[i][j] = AVRational(m.display_primaries[i][j])
		}
	}
	for i := range white {
		white[i] = AVRational(m.white_point[i])
	}
	return rgb, white, m.has_primaries != 0
}

// SetPrimaries sets the x and y of red, green and blue, and of the white point
func (m *AVMasteringDisplayMetadata) SetPrimaries(rgb [3][2]AVRational, white [2]AVRational) {
	for i := range rgb {
		for j := range rgb[i] {
			m.display_primaries[i][j] = C.AVRational(rgb[i][j])
		}
	}
	for i := range white {
		m.white_point[i] = C.AVRational(white[i])
	}
	m.has_primaries = 1
}

// Luminance returns the least and most, in candelas per square metre, or false when
// they aren't known
func (m *AVMasteringDisplayMetadata) Luminance() (least, most AVRational, ok bool) {
	return AVRational(m.min_luminance), AVRational(m.max_luminance), m.has_luminance != 0
}

// SetLuminance sets the least and most, in candelas per square metre
func (m *AVMasteringDisplayMetadata) SetLuminance(least, most AVRational) {
	m.min_luminance, m.max_luminance, m.has_luminance = C.AVRational(least), C.AVRational(most), 1
}

////////////////////////////////////////////////////////////////////////////////
// AVContentLightMetadata

// NewAVContentLightMetadata returns the most light of a pixel, and the most average
// light of a frame, in candelas per square metre
func NewAVContentLightMetadata(pixel, frame uint) *AVContentLightMetadata {
	return &AVContentLightMetadata{MaxCLL: C.uint(pixel), MaxFALL: C.uint(frame)}
}

// Levels returns the most light of a pixel, and the most average light of a frame, in
// candelas per square metre
func (m *AVContentLightMetadata) Levels() (pixel, frame uint) {
	return uint(m.MaxCLL), uint(m.MaxFALL)
}

////////////////////////////////////////////////////////////////////////////////
// BINDINGS

// AVUtil_frame_mastering_display returns a copy of the mastering display metadata of a
// frame, or nil when it has none
func AVUtil_frame_mastering_display(frame *AVFrame) *AVMasteringDisplayMetadata {
	var m AVMasteringDisplayMetadata
	if C.go_frame_side_data((*C.AVFrame)(frame), C.AV_FRAME_DATA_MASTERING_DISPLAY_METADATA, unsafe.Pointer(&m), C.size_t(unsafe.Sizeof(m))) == 0 {
		return nil
	}
	return &m
}

// AVUtil_frame_content_light returns a copy of the content light level of a frame, or
// nil when it has none
func AVUtil_frame_content_light(frame *AVFrame) *AVContentLightMetadata {
	var m AVContentLightMetadata
	if C.go_frame_side_data((*C.AVFrame)(frame), C.AV_FRAME_DATA_CONTENT_LIGHT_LEVEL, unsafe.Pointer(&m), C.size_t(unsafe.Sizeof(m))) == 0 {
		return nil
	}
	return &m
}

// MasteringDisplay returns a copy of the mastering display metadata of the parameters,
// or nil when they have none
func (ctx *AVCodecParameters) MasteringDisplay() *AVMasteringDisplayMetadata {
	var m AVMasteringDisplayMetadata
	if C.go_par_side_data((*C.AVCodecParameters)(ctx), C.AV_PKT_DATA_MASTERING_DISPLAY_METADATA, unsafe.Pointer(&m), C.size_t(unsafe.Sizeof(m))) == 0 {
		return nil
	}
	return &m
}

// ContentLight returns a copy of the content light level of the parameters, or nil when
// they have none
func (ctx *AVCodecParameters) ContentLight() *AVContentLightMetadata {
	var m AVContentLightMetadata
	if C.go_par_side_data((*C.AVCodecParameters)(ctx), C.AV_PKT_DATA_CONTENT_LIGHT_LEVEL, unsafe.Pointer(&m), C.size_t(unsafe.Sizeof(m))) == 0 {
		return nil
	}
	return &m
}

// SetMasteringDisplay sets the mastering display metadata for an encoder to write,
// before it's opened
func (ctx *AVCodecContext) SetMasteringDisplay(m *AVMasteringDisplayMetadata) error {
	if m == nil {
		return AVError(syscall.EINVAL)
	}
	if ret := C.go_encoder_side_data((*C.AVCodecContext)(ctx), C.AV_FRAME_DATA_MASTERING_DISPLAY_METADATA, unsafe.Pointer(m), C.size_t(unsafe.Sizeof(*m))); ret < 0 {
		return AVError(ret)
	}
	return nil
}

// SetContentLight sets the content light level for an encoder to write, before it's
// opened
func (ctx *AVCodecContext) SetContentLight(m *AVContentLightMetadata) error {
	if m == nil {
		return AVError(syscall.EINVAL)
	}
	if ret := C.go_encoder_side_data((*C.AVCodecContext)(ctx), C.AV_FRAME_DATA_CONTENT_LIGHT_LEVEL, unsafe.Pointer(m), C.size_t(unsafe.Sizeof(*m))); ret < 0 {
		return AVError(ret)
	}
	return nil
}
