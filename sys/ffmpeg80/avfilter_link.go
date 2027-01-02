package ffmpeg

import (
	"unsafe"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavfilter
#include <libavfilter/avfilter.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

// AVFilterLink is a link between two filters, whose format is known once the
// graph is configured
type AVFilterLink C.struct_AVFilterLink

////////////////////////////////////////////////////////////////////////////////
// AVFilterContext

// Return the link to an input pad, or nil if there's none.
func (c *AVFilterContext) InputLink(pad uint) *AVFilterLink {
	return avfilter_link(c.inputs, c.nb_inputs, pad)
}

// Return the link from an output pad, or nil if there's none.
func (c *AVFilterContext) OutputLink(pad uint) *AVFilterLink {
	return avfilter_link(c.outputs, c.nb_outputs, pad)
}

////////////////////////////////////////////////////////////////////////////////
// PROPERTIES

// Return the media type of the frames
func (l *AVFilterLink) Type() AVMediaType {
	return AVMediaType(l._type)
}

// Return the timebase of the frames' timestamps
func (l *AVFilterLink) TimeBase() AVRational {
	return AVRational(l.time_base)
}

// Return the pixel format of video frames
func (l *AVFilterLink) PixelFormat() AVPixelFormat {
	return AVPixelFormat(l.format)
}

// Return the width of video frames
func (l *AVFilterLink) Width() int {
	return int(l.w)
}

// Return the height of video frames
func (l *AVFilterLink) Height() int {
	return int(l.h)
}

// Return the sample aspect ratio of video frames
func (l *AVFilterLink) SampleAspectRatio() AVRational {
	return AVRational(l.sample_aspect_ratio)
}

// Return the color space of video frames
func (l *AVFilterLink) ColorSpace() AVColorSpace {
	return AVColorSpace(l.colorspace)
}

// Return the color range of video frames
func (l *AVFilterLink) ColorRange() AVColorRange {
	return AVColorRange(l.color_range)
}

// Return a new reference to the pool of video frames which are on a device, or nil, which
// the caller frees with AVUtil_buffer_unref
func (l *AVFilterLink) HWFramesContext() *AVBufferRef {
	return (*AVBufferRef)(C.avfilter_link_get_hw_frames_ctx((*C.AVFilterLink)(l)))
}

// Return the sample format of audio frames
func (l *AVFilterLink) SampleFormat() AVSampleFormat {
	return AVSampleFormat(l.format)
}

// Return the sample rate of audio frames
func (l *AVFilterLink) SampleRate() int {
	return int(l.sample_rate)
}

// Return the channel layout of audio frames. It's the link's, so it isn't
// valid once the graph is freed, and isn't freed with
// AVUtil_channel_layout_uninit.
func (l *AVFilterLink) ChannelLayout() AVChannelLayout {
	return AVChannelLayout(l.ch_layout)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func avfilter_link(links **C.AVFilterLink, count C.uint, pad uint) *AVFilterLink {
	if links == nil || pad >= uint(count) {
		return nil
	}
	return (*AVFilterLink)(unsafe.Slice(links, int(count))[pad])
}
