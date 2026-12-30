package reader

import (
	"context"
	"errors"
	"io"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// DecodeOpt is an option for one call to Reader.Decode
type DecodeOpt func(*decodeOpts) error

type decodeOpts struct {
	from, to time.Duration
	ranged   bool
}

// window is the part of a file which Decode reads. The timestamps of its packets
// are moved so that they start at zero.
type window struct {
	reader  *Reader
	origin  time.Duration // What becomes zero, in the file's own timestamps
	length  time.Duration // Or zero, for the rest of the file
	whole   bool          // From the start of the file, including what's before zero
	stream  int           // The stream which was seeked, or -1
	first   int64         // Its first keyframe, in its own timestamps
	started map[int]bool  // Video streams which have had a keyframe
	passing map[int]bool  // Video streams which have had one in the range
	waiting map[int]bool  // Audio and video streams which haven't ended
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

const (
	noTimestamp = int64(ff.AV_NOPTS_VALUE)

	// seekMargin is how long before the first keyframe to read from, as other
	// streams' packets for the same time may be stored before it
	seekMargin = time.Second
)

// nanoseconds is the timebase of a time.Duration
var nanoseconds = ff.AVUtil_rational(1, int(time.Second))

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// WithRange reads part of a file, between two times from its start, or to its end
// when the second is zero. Timestamps are moved, to start at zero.
//
// With only a decoder, the first frame is the first one at or after the time, and
// audio is cut to the sample. With a function for packets, it all starts at the
// video keyframe at or before the time, which KeyframeBefore returns, as video
// can't be decoded without it. Packets end in the order they're decoded, so some
// video may be presented just after the end.
//
// The input needs to be one which can seek, unless it's read from the start for the
// first time.
func WithRange(from, to time.Duration) DecodeOpt {
	return func(o *decodeOpts) error {
		if from < 0 || to < 0 || (to > 0 && to <= from) {
			return gomedia.ErrBadParameter.Withf("the range %v to %v isn't valid", from, to)
		}
		o.from, o.to, o.ranged = from, to, true
		return nil
	}
}

// KeyframeBefore returns the time, from the start of the file, of the last keyframe
// of its best video stream which is at or before a time, or of its audio when it has
// no video. It's where packets start with WithRange. It moves the reader, so what's
// read next is with WithRange, or after Seek.
func (r *Reader) KeyframeBefore(ctx context.Context, at time.Duration) (time.Duration, error) {
	r.Lock()
	defer r.Unlock()
	if r.input == nil {
		return 0, gomedia.ErrInternalError.With("reader is closed")
	} else if at <= 0 {
		return 0, nil
	}
	stream, exists := r.seekStream(nil)
	if !exists {
		return 0, gomedia.ErrNotFound.With("the file has no audio or video")
	}
	defer r.watch(ctx)()
	ts, exists, err := r.findKeyframe(ctx, stream, at)
	if err != nil || !exists {
		return 0, err
	}
	return max(0, r.duration(stream, ts)-r.start()), nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - READER

// start returns when the file starts, in its own timestamps. It's zero when that's
// before zero, as it's then what an audio encoder adds, which isn't played.
func (r *Reader) start() time.Duration {
	start := r.input.StartTime()
	if start == noTimestamp {
		return 0
	}
	return max(0, time.Duration(start)*(time.Second/time.Duration(ff.AV_TIME_BASE)))
}

// duration returns a stream's timestamp as a time
func (r *Reader) duration(stream int, ts int64) time.Duration {
	return time.Duration(ff.AVUtil_rational_rescale_q(ts, r.input.Stream(stream).TimeBase(), nanoseconds))
}

// timestamp returns a time in a stream's timebase
func (r *Reader) timestamp(stream int, d time.Duration) int64 {
	return ff.AVUtil_rational_rescale_q(int64(d), nanoseconds, r.input.Stream(stream).TimeBase())
}

// seekStream returns the best video stream, or audio when there's no video, of
// those in a decoder, or of the file when it's nil
func (r *Reader) seekStream(decoder *Decoder) (int, bool) {
	var streams []int
	for index := range r.Streams() {
		if decoder == nil || decoder.has(index) {
			streams = append(streams, index)
		}
	}
	for _, t := range []profile.CodecType{profile.Video, profile.Audio} {
		if stream, exists := r.BestStreamOf(t, streams); exists {
			return stream, true
		}
	}
	return 0, false
}

// findKeyframe returns the timestamp of a stream's last keyframe at or before a
// time from the start of the file, or false when there's none. A format without an
// index may seek to after it, so it then tries from earlier.
func (r *Reader) findKeyframe(ctx context.Context, stream int, at time.Duration) (int64, bool, error) {
	packet := ff.AVCodec_packet_alloc()
	if packet == nil {
		return 0, false, gomedia.ErrInternalError.With("failed to allocate packet")
	}
	defer ff.AVCodec_packet_free(packet)

	target := r.timestamp(stream, r.start()+at)
	for back := time.Duration(0); ; back = max(2*back, time.Second) {
		from := max(0, at-back)
		if err := r.seek(ctx, stream, r.start()+from); err != nil {
			return 0, false, err
		}
		result, found := int64(0), false
		for {
			ff.AVCodec_packet_unref(packet)
			if err := r.read(ctx, packet); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return 0, false, err
			}
			pts, dts := timestamps(packet)
			if packet.StreamIndex() != stream {
				// It may have ended long before the others
				if dts != noTimestamp && r.duration(packet.StreamIndex(), dts) > r.start()+at+maxJump {
					break
				}
				continue
			} else if dts == noTimestamp {
				continue
			}
			if packet.Flags()&ff.AV_PKT_FLAG_KEY != 0 && pts <= target && (!found || pts > result) {
				result, found = pts, true
			}
			if dts > target {
				break
			}
		}
		if found || from == 0 {
			return result, found, nil
		}
	}
}

// newWindow seeks to a range, and returns what's in it
func (r *Reader) newWindow(ctx context.Context, o decodeOpts, packets bool, decoder *Decoder) (*window, error) {
	w := &window{reader: r, origin: r.start() + o.from, stream: -1, started: make(map[int]bool), passing: make(map[int]bool), waiting: make(map[int]bool)}
	if packets {
		decoder = nil
	}
	for index, stream := range r.Streams() {
		if t := stream.Type(); (t == profile.Video || t == profile.Audio) && (decoder == nil || decoder.has(index)) {
			w.waiting[index] = true
		}
	}

	stream, exists := r.seekStream(decoder)
	switch {
	case o.from == 0 && !r.begun:
		w.whole = true
	case !exists:
		return nil, gomedia.ErrBadParameter.With("a range needs audio or video")
	case o.from == 0:
		w.whole = true
		if err := r.seek(ctx, stream, w.origin); err != nil {
			return nil, err
		}
	default:
		ts, found, err := r.findKeyframe(ctx, stream, o.from)
		if err != nil {
			return nil, err
		}
		start := r.start()
		if found {
			w.stream, w.first = stream, ts
			start = r.duration(stream, ts)
		}
		if packets {
			// Everything starts with the keyframe
			w.origin, w.whole = start, start <= r.start()
		}
		if err := r.seek(ctx, stream, max(r.start(), start-seekMargin)); err != nil {
			return nil, err
		}
	}
	if o.to > 0 {
		w.length = r.start() + o.to - w.origin
	}
	return w, nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - WINDOW

// packet moves a packet's timestamps, and returns whether it's one to pass on, and
// one to decode, which may be before the range. It's the end when every audio and
// video stream has passed it.
func (w *window) packet(packet *Packet) (pass, decode, end bool) {
	index := packet.StreamIndex()
	stream := w.reader.input.Stream(index)
	pts, dts := timestamps(packet)
	key := packet.Flags()&ff.AV_PKT_FLAG_KEY != 0
	kind := stream.CodecPar().CodecType()

	// Video starts with a keyframe
	if kind == ff.AVMEDIA_TYPE_VIDEO && !w.whole && !w.started[index] {
		if !key || (index == w.stream && pts != noTimestamp && pts < w.first) {
			return false, false, false
		}
		w.started[index] = true
	}
	if dts == noTimestamp {
		return true, true, false
	}

	offset := w.reader.timestamp(index, w.origin)
	if ts := packet.Pts(); ts != noTimestamp {
		packet.SetPts(ts - offset)
	}
	if ts := packet.Dts(); ts != noTimestamp {
		packet.SetDts(ts - offset)
	}
	pts, dts = pts-offset, dts-offset
	if w.length > 0 && dts >= w.reader.timestamp(index, w.length) {
		// A stream may have ended before the range does, so its end isn't read
		delete(w.waiting, index)
		return false, false, len(w.waiting) == 0 || dts >= w.reader.timestamp(index, w.length+maxJump)
	}
	pass = w.whole || pts >= 0
	if kind == ff.AVMEDIA_TYPE_VIDEO && !w.whole {
		// One which isn't the stream which was seeked may start later, as what
		// depends on a keyframe before the range isn't any use without it
		w.passing[index] = w.passing[index] || (key && pass)
		pass = pass && w.passing[index]
	}
	return pass, pass || kind != ff.AVMEDIA_TYPE_SUBTITLE, false
}

// frame returns a frame, which may be a part of an audio frame, or nil when it's
// not in the range. The one it's given is closed when it isn't returned.
func (w *window) frame(f frame.Frame, raw *ff.AVFrame) (frame.Frame, error) {
	ts := raw.BestEffortTs()
	if ts == noTimestamp {
		ts = raw.Pts()
	}
	if ts == noTimestamp {
		return f, nil
	}
	audio, ok := f.(*frame.AudioFrame)
	if !ok {
		if (ts < 0 && !w.whole) || (w.length > 0 && ts >= ff.AVUtil_rational_rescale_q(int64(w.length), nanoseconds, raw.TimeBase())) {
			return nil, f.Close()
		}
		return f, nil
	}

	// Audio is cut to the sample
	samples := ff.AVUtil_rational(1, raw.SampleRate())
	at := ff.AVUtil_rational_rescale_q(ts, raw.TimeBase(), samples)
	first, last := int64(0), int64(raw.NumSamples())
	if !w.whole {
		first = max(first, -at)
	}
	if w.length > 0 {
		last = min(last, ff.AVUtil_rational_rescale_q(int64(w.length), nanoseconds, samples)-at)
	}
	if first == 0 && last == int64(raw.NumSamples()) {
		return f, nil
	}
	defer f.Close()
	if first >= last {
		return nil, nil
	}
	return cut(audio, int(first), int(last), ts+ff.AVUtil_rational_rescale_q(first, samples, raw.TimeBase()))
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// timestamps returns when a packet is presented and decoded, each of which is the
// other when it isn't known
func timestamps(packet *Packet) (pts, dts int64) {
	pts, dts = packet.Pts(), packet.Dts()
	if pts == noTimestamp {
		pts = dts
	} else if dts == noTimestamp {
		dts = pts
	}
	return pts, dts
}

// cut returns a copy of some of an audio frame's samples
func cut(src *frame.AudioFrame, first, last int, ts int64) (*frame.AudioFrame, error) {
	dst, err := frame.NewAudioFrame(src.Stream())
	if err != nil {
		return nil, err
	}
	dst.SetSampleFormat(src.SampleFormat())
	dst.SetSampleRate(src.SampleRate())
	dst.SetNumSamples(last - first)
	if err := dst.SetChannelLayout(src.ChannelLayout()); err != nil {
		return nil, errors.Join(err, dst.Close())
	} else if err := dst.AllocateBuffers(); err != nil {
		return nil, errors.Join(err, dst.Close())
	} else if err := ff.AVUtil_frame_copy_props(dst.AVFrame, src.AVFrame); err != nil {
		return nil, errors.Join(err, dst.Close())
	}
	if err := ff.AVUtil_samples_copy(dst.AVFrame, src.AVFrame, 0, first, last-first); err != nil {
		return nil, errors.Join(err, dst.Close())
	}
	dst.SetTimeBase(src.TimeBase())
	dst.SetPts(ts)
	dst.SetBestEffortTs(ts)
	return dst, nil
}
