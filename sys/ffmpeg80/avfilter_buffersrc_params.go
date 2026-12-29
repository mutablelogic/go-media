package ffmpeg

import (
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavfilter libavutil
#include <libavfilter/buffersrc.h>
#include <libavutil/channel_layout.h>
#include <libavutil/mem.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// AVBufferSrcParameters are the format of the frames which are added to a
// buffer source. Those which aren't set don't change the buffer source.
type AVBufferSrcParameters C.AVBufferSrcParameters

// AVBufferRef is a reference to a buffer
type AVBufferRef C.AVBufferRef

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// Allocate parameters for a buffer source, which should be freed with
// AVBufferSrc_parameters_free
func AVBufferSrc_parameters_alloc() *AVBufferSrcParameters {
	return (*AVBufferSrcParameters)(C.av_buffersrc_parameters_alloc())
}

// Free parameters for a buffer source
func AVBufferSrc_parameters_free(params *AVBufferSrcParameters) {
	if params != nil {
		C.av_channel_layout_uninit(&params.ch_layout)
		C.av_free(unsafe.Pointer(params))
	}
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Set a buffer source's parameters, which are copied. The filter should be
// allocated with AVFilterGraph_alloc_filter, and not initialized yet.
func AVBufferSrc_parameters_set(ctx *AVFilterContext, params *AVBufferSrcParameters) error {
	if ret := C.av_buffersrc_parameters_set((*C.AVFilterContext)(ctx), (*C.AVBufferSrcParameters)(params)); ret < 0 {
		return AVError(ret)
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PROPERTIES

// Set the timebase of the frames' timestamps
func (p *AVBufferSrcParameters) SetTimeBase(time_base AVRational) {
	p.time_base = C.AVRational(time_base)
}

// Set the pixel format of video frames
func (p *AVBufferSrcParameters) SetPixFmt(format AVPixelFormat) {
	p.format = C.int(format)
}

// Set the size of video frames
func (p *AVBufferSrcParameters) SetSize(width, height int) {
	p.width, p.height = C.int(width), C.int(height)
}

// Set the sample aspect ratio of video frames
func (p *AVBufferSrcParameters) SetSampleAspectRatio(sample_aspect_ratio AVRational) {
	p.sample_aspect_ratio = C.AVRational(sample_aspect_ratio)
}

// Set the frame rate of video, when it's known and constant
func (p *AVBufferSrcParameters) SetFrameRate(frame_rate AVRational) {
	p.frame_rate = C.AVRational(frame_rate)
}

// Set the color space of video frames
func (p *AVBufferSrcParameters) SetColorSpace(color_space AVColorSpace) {
	p.color_space = C.enum_AVColorSpace(color_space)
}

// Set the color range of video frames
func (p *AVBufferSrcParameters) SetColorRange(color_range AVColorRange) {
	p.color_range = C.enum_AVColorRange(color_range)
}

// Set the hardware frames context of video frames, which a hardware pixel
// format needs. It isn't owned by the parameters.
func (p *AVBufferSrcParameters) SetHWFramesContext(ctx *AVBufferRef) {
	p.hw_frames_ctx = (*C.AVBufferRef)(ctx)
}

// Set the sample format of audio frames
func (p *AVBufferSrcParameters) SetSampleFormat(format AVSampleFormat) {
	p.format = C.int(format)
}

// Set the sample rate of audio frames
func (p *AVBufferSrcParameters) SetSampleRate(sample_rate int) {
	p.sample_rate = C.int(sample_rate)
}

// Set the channel layout of audio frames, which is copied
func (p *AVBufferSrcParameters) SetChannelLayout(ch_layout AVChannelLayout) error {
	if ret := C.av_channel_layout_copy(&p.ch_layout, (*C.AVChannelLayout)(&ch_layout)); ret < 0 {
		return AVError(ret)
	}
	return nil
}
