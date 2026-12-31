package reader

import (
	"context"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// skips is which streams of an HLS playlist have been skipped, since the last Seek, and
// what it needs to go back for them
type skips struct {
	now     []int // The streams which are left out at the moment
	streams map[int]bool
	last    *seekPoint    // The last packet which was read, of any stream
	read    map[int]int64 // The last of each stream
	until   map[int]int64 // Packets up to these were read before it went back
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// canSkip returns whether streams are skipped. Only those of HLS are, which FFmpeg
// doesn't download then. For other formats there's less to save, and it doesn't return
// to check whether it's cancelled while it only finds packets which are skipped.
func (r *Reader) canSkip() bool {
	format := r.input.Input()
	return r.wait != nil && !r.continuous && format != nil && format.Name() == "hls"
}

// skip has the input leave out the streams which aren't needed, until the function it
// returns is called, and goes back for those which are and were left out before
func (r *Reader) skip(ctx context.Context, needed func(stream int) bool) (func(), error) {
	if !r.canSkip() {
		return func() {}, nil
	}
	skipped, some := make(map[*ff.AVStream]ff.AVDiscard), false
	for _, stream := range r.input.Streams() {
		if index := stream.Index(); !needed(index) {
			skipped[stream] = stream.Discard()
		} else if some = true; r.skips.streams[index] {
			if err := r.goBack(ctx, index); err != nil {
				return nil, err
			}
		}
	}
	if !some {
		return func() {}, nil
	}
	for stream := range skipped {
		stream.SetDiscard(ff.AVDISCARD_ALL)
		r.skips.now = append(r.skips.now, stream.Index())
	}
	return func() {
		r.skips.now = nil
		for stream, discard := range skipped {
			stream.SetDiscard(discard)
		}
	}, nil
}

// goBack seeks to where the reader is, as FFmpeg doesn't return there for a stream which
// it skipped. What's been read since the keyframe before that isn't read again.
func (r *Reader) goBack(ctx context.Context, stream int) error {
	last, read := r.skips.last, r.skips.read
	if last == nil {
		// Nothing's been read since it started, or the last Seek
		r.rewind(stream)
		if r.interrupted {
			return gomedia.ErrNotImplemented.Withf("stream %d was skipped, and the input can't go back for it", stream)
		}
		return nil
	}
	defer r.watch(ctx)()
	if err := ff.AVFormat_seek_frame(r.input, last.stream, last.ts, ff.AVSEEK_FLAG_BACKWARD); err != nil {
		return gomedia.ErrNotImplemented.Withf("stream %d was skipped, and the input can't go back for it, such as when it's live: %v", stream, err)
	}
	r.dropAhead()
	until, from := make(map[int]int64), r.input.Stream(last.stream).TimeBase()
	for _, s := range r.input.Streams() {
		if ts, exists := read[s.Index()]; !r.skips.streams[s.Index()] {
			// None of it is left out, even when it's stored before the last packet
			if exists {
				until[s.Index()] = ts
			}
		} else {
			until[s.Index()] = ff.AVUtil_rational_rescale_q(last.ts, from, s.TimeBase()) - 1
		}
	}
	r.skips = skips{last: last, read: read, until: until}
	return nil
}

// begin remembers the streams which are left out, as something's about to be read
func (r *Reader) begin() {
	for _, stream := range r.skips.now {
		if r.skips.streams == nil {
			r.skips.streams = make(map[int]bool)
		}
		r.skips.streams[stream] = true
	}
	r.skips.now = nil
}

// note keeps where a packet which is read is
func (r *Reader) note(packet *ff.AVPacket) {
	if packet.Dts() == int64(ff.AV_NOPTS_VALUE) || !r.canSkip() {
		return
	}
	if r.skips.read == nil {
		r.skips.read = make(map[int]int64)
	}
	r.skips.read[packet.StreamIndex()] = packet.Dts()
	r.skips.last = &seekPoint{packet.StreamIndex(), packet.Dts()}
}

// again returns whether a packet was read before it went back
func (r *Reader) again(packet *ff.AVPacket) bool {
	until, exists := r.skips.until[packet.StreamIndex()]
	if exists && packet.Dts() != int64(ff.AV_NOPTS_VALUE) && packet.Dts() <= until {
		return true
	}
	delete(r.skips.until, packet.StreamIndex())
	return false
}
