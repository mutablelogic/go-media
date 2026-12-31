package ffmpeg

import (
	"encoding/json"
)

////////////////////////////////////////////////////////////////////////////////
// CGO

/*
#cgo pkg-config: libavformat
#include <libavformat/avformat.h>
*/
import "C"

////////////////////////////////////////////////////////////////////////////////
// TYPES

type (
	AVStream  C.struct_AVStream
	AVDiscard C.enum_AVDiscard
)

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	AVDISCARD_NONE     AVDiscard = C.AVDISCARD_NONE     ///< discard nothing
	AVDISCARD_DEFAULT  AVDiscard = C.AVDISCARD_DEFAULT  ///< discard useless packets like 0 size packets in avi
	AVDISCARD_NONREF   AVDiscard = C.AVDISCARD_NONREF   ///< discard all non reference
	AVDISCARD_BIDIR    AVDiscard = C.AVDISCARD_BIDIR    ///< discard all bidirectional frames
	AVDISCARD_NONINTRA AVDiscard = C.AVDISCARD_NONINTRA ///< discard all non intra frames
	AVDISCARD_NONKEY   AVDiscard = C.AVDISCARD_NONKEY   ///< discard all frames except keyframes
	AVDISCARD_ALL      AVDiscard = C.AVDISCARD_ALL      ///< discard all
)

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (ctx *AVStream) MarshalJSON() ([]byte, error) {
	type jsonAVStream struct {
		Index       int                `json:"index"`
		Id          int                `json:"id"`
		CodecPar    *AVCodecParameters `json:"codec_par,omitempty"`
		StartTime   AVTimestamp        `json:"start_time"`
		Duration    AVTimestamp        `json:"duration"`
		NumFrames   int64              `json:"num_frames,omitempty"`
		TimeBase    AVRational         `json:"time_base,omitempty"`
		Disposition AVDisposition      `json:"disposition,omitempty"`
	}
	return json.Marshal(jsonAVStream{
		Index:       int(ctx.index),
		Id:          int(ctx.id),
		CodecPar:    (*AVCodecParameters)(ctx.codecpar),
		StartTime:   AVTimestamp(ctx.start_time),
		Duration:    AVTimestamp(ctx.duration),
		NumFrames:   int64(ctx.nb_frames),
		TimeBase:    AVRational(ctx.time_base),
		Disposition: AVDisposition(ctx.disposition),
	})
}

func (ctx *AVStream) String() string {
	return marshalToString(ctx)
}

////////////////////////////////////////////////////////////////////////////////
// PROPERTIES

func (ctx *AVStream) Index() int {
	return int(ctx.index)
}

func (ctx *AVStream) Id() int {
	return int(ctx.id)
}

func (ctx *AVStream) SetId(id int) {
	ctx.id = C.int(id)
}

func (ctx *AVStream) CodecPar() *AVCodecParameters {
	return (*AVCodecParameters)(ctx.codecpar)
}

func (ctx *AVStream) TimeBase() AVRational {
	return AVRational(ctx.time_base)
}

func (ctx *AVStream) SetTimeBase(time_base AVRational) {
	ctx.time_base = C.AVRational(time_base)
}

func (ctx *AVStream) Metadata() *AVDictionary {
	return &AVDictionary{ctx.metadata}
}

func (ctx *AVStream) SetMetadata(dict *AVDictionary) {
	if dict == nil {
		ctx.metadata = nil
	} else {
		ctx.metadata = dict.ctx
	}
}

func (ctx *AVStream) Disposition() AVDisposition {
	return AVDisposition(ctx.disposition)
}

func (ctx *AVStream) SetDisposition(disposition AVDisposition) {
	ctx.disposition = C.int(disposition)
}

// Discard returns which packets of the stream aren't read
func (ctx *AVStream) Discard() AVDiscard {
	return AVDiscard(ctx.discard)
}

// SetDiscard sets which packets of the stream aren't read. Some formats don't read or
// download what they're stored in either.
func (ctx *AVStream) SetDiscard(discard AVDiscard) {
	ctx.discard = C.enum_AVDiscard(discard)
}

func (ctx *AVStream) StartTime() int64 {
	return int64(ctx.start_time)
}

// SampleAspectRatio returns the sample aspect ratio the container gives the
// stream, such as from Matroska's display size or MP4's pasp box, or 0:1 if
// it doesn't give one
func (ctx *AVStream) SampleAspectRatio() AVRational {
	return AVRational(ctx.sample_aspect_ratio)
}

// SetSampleAspectRatio sets the sample aspect ratio, which a muxer such as
// MP4's or Matroska's writes. It's the same as the codec parameters', or
// writing the header is an error.
func (ctx *AVStream) SetSampleAspectRatio(aspect AVRational) {
	ctx.sample_aspect_ratio = C.struct_AVRational(aspect)
}

// AvgFrameRate returns the average frame rate, or 0:1 when it isn't known
func (ctx *AVStream) AvgFrameRate() AVRational {
	return AVRational(ctx.avg_frame_rate)
}

// SetAvgFrameRate sets the average frame rate, which a muxer such as
// Matroska's writes
func (ctx *AVStream) SetAvgFrameRate(rate AVRational) {
	ctx.avg_frame_rate = C.struct_AVRational(rate)
}

func (ctx *AVStream) Duration() int64 {
	return int64(ctx.duration)
}

func (ctx *AVStream) NumFrames() int64 {
	return int64(ctx.nb_frames)
}

func (ctx *AVStream) AttachedPic() *AVPacket {
	if ctx.disposition&C.AV_DISPOSITION_ATTACHED_PIC == 0 {
		return nil
	} else {
		return (*AVPacket)(&ctx.attached_pic)
	}
}

func (ctx *AVStream) SetAttachedPic(pkt *AVPacket) {
	if pkt != nil {
		ctx.attached_pic = *(*C.AVPacket)(pkt)
	}
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

func AVFormat_new_stream(ctx *AVFormatContext, c *AVCodec) *AVStream {
	return (*AVStream)(C.avformat_new_stream((*C.struct_AVFormatContext)(ctx), (*C.struct_AVCodec)(c)))
}

// Find the best stream given the media type, wanted stream number, and related stream number.
func AVFormat_find_best_stream(ctx *AVFormatContext, t AVMediaType, wanted int, related int) (int, *AVCodec, error) {
	var codec *C.struct_AVCodec
	ret := int(C.av_find_best_stream((*C.struct_AVFormatContext)(ctx), (C.enum_AVMediaType)(t), C.int(wanted), C.int(related), (**C.struct_AVCodec)(&codec), 0))
	if ret < 0 {
		return 0, nil, AVError(ret)
	} else {
		return ret, (*AVCodec)(codec), nil
	}
}

////////////////////////////////////////////////////////////////////////////////
// FUNCTIONS - av_guess_frame_rate

// AVFormat_guess_frame_rate returns the frame rate of a stream, from the
// container and codec, or 0/1 when it isn't known.
func AVFormat_guess_frame_rate(ctx *AVFormatContext, stream *AVStream) AVRational {
	return AVRational(C.av_guess_frame_rate((*C.AVFormatContext)(ctx), (*C.AVStream)(stream), nil))
}
