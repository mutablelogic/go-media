package ffmpeg

import "unsafe"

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
	AVFormatContext C.struct_AVFormatContext
	AVProgram       C.struct_AVProgram
)

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Allocate an AVFormatContext.
func AVFormat_alloc_context() *AVFormatContext {
	return (*AVFormatContext)(C.avformat_alloc_context())
}

// Free an AVFormatContext and all its streams.
func AVFormat_free_context(ctx *AVFormatContext) {
	C.avformat_free_context((*C.struct_AVFormatContext)(ctx))
}

func (ctx *AVFormatContext) Input() *AVInputFormat {
	return (*AVInputFormat)(ctx.iformat)
}

func (ctx *AVFormatContext) Output() *AVOutputFormat {
	return (*AVOutputFormat)(ctx.oformat)
}

func (ctx *AVFormatContext) Metadata() *AVDictionary {
	return &AVDictionary{ctx.metadata}
}

func (ctx *AVFormatContext) SetMetadata(dict *AVDictionary) {
	if dict == nil {
		ctx.metadata = nil
	} else {
		ctx.metadata = dict.ctx
	}
}

func (ctx *AVFormatContext) SetPb(pb *AVIOContextEx) {
	if pb == nil {
		ctx.pb = nil
	} else {
		ctx.pb = (*C.struct_AVIOContext)(pb.AVIOContext)
	}
}

func (ctx *AVFormatContext) NumStreams() uint {
	return uint(ctx.nb_streams)
}

func (ctx *AVFormatContext) Streams() []*AVStream {
	return cAVStreamSlice(unsafe.Pointer(ctx.streams), C.int(ctx.nb_streams))
}

func (ctx *AVFormatContext) Stream(stream int) *AVStream {
	streams := ctx.Streams()
	if stream < 0 || stream >= len(streams) {
		return nil
	} else {
		return streams[stream]
	}
}

func (ctx *AVFormatContext) Flags() AVFormatFlag {
	return AVFormatFlag(ctx.flags)
}

func (ctx *AVFormatContext) SetFlags(flag AVFormatFlag) {
	ctx.flags = C.int(flag)
}

func (ctx *AVFormatContext) Duration() int64 {
	return int64(ctx.duration)
}

func (ctx *AVFormatContext) StartTime() int64 {
	return int64(ctx.start_time)
}

func (ctx *AVFormatContext) BitRate() int64 {
	return int64(ctx.bit_rate)
}

func (ctx *AVFormatContext) Filename() string {
	return C.GoString(ctx.url)
}

func (ctx *AVFormatContext) ProbeSize() int64 {
	return int64(ctx.probesize)
}

func (ctx *AVFormatContext) SetProbeSize(size int64) {
	ctx.probesize = C.int64_t(size)
}

func (ctx *AVFormatContext) MaxAnalyzeDuration() int64 {
	return int64(ctx.max_analyze_duration)
}

func (ctx *AVFormatContext) SetMaxAnalyzeDuration(duration int64) {
	ctx.max_analyze_duration = C.int64_t(duration)
}

func (ctx *AVFormatContext) NumChapters() uint {
	return uint(ctx.nb_chapters)
}

func (ctx *AVFormatContext) Chapters() []*AVChapter {
	return cAVChapterSlice(unsafe.Pointer(ctx.chapters), C.int(ctx.nb_chapters))
}

// Programs returns the programs, such as the channels of a recording of television,
// or nil when there aren't any
func (ctx *AVFormatContext) Programs() []*AVProgram {
	if ctx.programs == nil || ctx.nb_programs == 0 {
		return nil
	}
	return unsafe.Slice((**AVProgram)(unsafe.Pointer(ctx.programs)), int(ctx.nb_programs))
}

// StreamIndexes returns the indexes of a program's streams
func (p *AVProgram) StreamIndexes() []int {
	if p.stream_index == nil {
		return nil
	}
	result := make([]int, p.nb_stream_indexes)
	for i, index := range unsafe.Slice(p.stream_index, len(result)) {
		result[i] = int(index)
	}
	return result
}

func (ctx *AVFormatContext) NumPrograms() uint {
	return uint(ctx.nb_programs)
}

func (ctx *AVFormatContext) ContextFlags() int {
	return int(ctx.ctx_flags)
}

// Seekable returns whether an input's I/O can seek, and its format doesn't say that it
// can't, as for a live stream. It's false for a format which opens its own.
func (ctx *AVFormatContext) Seekable() bool {
	return ctx.pb != nil && ctx.pb.seekable&C.AVIO_SEEKABLE_NORMAL != 0 && ctx.ctx_flags&C.AVFMTCTX_UNSEEKABLE == 0
}
