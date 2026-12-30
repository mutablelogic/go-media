package reader

import (
	"slices"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// rank is what a stream is chosen by, in order
type rank struct {
	decodes     int // One when it can be decoded
	disposition int // One when it's the default, and one when it isn't for people who can't see or hear well
	bitrate     int64
	pixels      int
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// rankOf returns the rank of a stream
func rankOf(stream *ff.AVStream) rank {
	par, disposition := stream.CodecPar(), stream.Disposition()
	result := rank{bitrate: par.BitRate()}

	// The parameters of a stream which has no packets aren't known
	known := true
	switch par.CodecType() {
	case ff.AVMEDIA_TYPE_AUDIO:
		layout := par.ChannelLayout()
		known = par.SampleRate() > 0 && layout.NumChannels() > 0
	case ff.AVMEDIA_TYPE_VIDEO:
		result.pixels = par.Width() * par.Height()
		known = result.pixels > 0
	}
	if known && ff.AVCodec_find_decoder(par.CodecID()) != nil {
		result.decodes = 1
	}
	if disposition.Is(ff.AV_DISPOSITION_DEFAULT) {
		result.disposition++
	}
	if !disposition.Is(ff.AV_DISPOSITION_HEARING_IMPAIRED) && !disposition.Is(ff.AV_DISPOSITION_VISUAL_IMPAIRED) {
		result.disposition++
	}
	return result
}

// related returns the streams which are in a program with one of the others, or all
// of them when none are
func (r *Reader) related(streams, others []int) []int {
	for _, other := range others {
		for _, program := range r.input.Programs() {
			indexes := program.StreamIndexes()
			if !slices.Contains(indexes, other) {
				continue
			}
			if result := slices.DeleteFunc(slices.Clone(streams), func(index int) bool {
				return !slices.Contains(indexes, index)
			}); len(result) > 0 {
				return result
			}
		}
	}
	return streams
}
