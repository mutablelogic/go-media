package frame

import (
	"math"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// Frame is the decoded (or to-be-encoded) output for a single stream. It is
// implemented by AudioFrame and VideoFrame (both backed by an AVFrame - the
// same underlying FFmpeg struct for either kind) and SubtitleFrame (backed
// by an AVSubtitle, which FFmpeg represents and codes completely separately
// from AVFrame, via its own legacy encode/decode API).
type Frame interface {
	Stream() int   // The stream this frame belongs to
	SetStream(int) // Reassign the stream this frame belongs to
	Close() error  // Release the frame's resources
}

// mediaFrame is the shared implementation behind AudioFrame and VideoFrame.
type mediaFrame struct {
	*ff.AVFrame
	stream int
}

// AudioFrame is a decoded (or to-be-encoded) audio frame.
type AudioFrame struct{ mediaFrame }

// VideoFrame is a decoded (or to-be-encoded) video frame.
type VideoFrame struct{ mediaFrame }

// SubtitleFrame is a decoded (or to-be-encoded) subtitle.
type SubtitleFrame struct {
	*ff.AVSubtitle
	stream        int
	header        string
	width, height int
}

var (
	_ Frame = (*AudioFrame)(nil)
	_ Frame = (*VideoFrame)(nil)
	_ Frame = (*SubtitleFrame)(nil)
)

//////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newMediaFrame(stream int) (mediaFrame, error) {
	f := ff.AVUtil_frame_alloc()
	if f == nil {
		return mediaFrame{}, gomedia.ErrInternalError.With("failed to allocate frame")
	}
	return mediaFrame{AVFrame: f, stream: stream}, nil
}

// NewAudioFrame allocates an audio frame for the given stream.
func NewAudioFrame(stream int) (*AudioFrame, error) {
	m, err := newMediaFrame(stream)
	if err != nil {
		return nil, err
	}
	return &AudioFrame{m}, nil
}

// NewVideoFrame allocates a video frame for the given stream.
func NewVideoFrame(stream int) (*VideoFrame, error) {
	m, err := newMediaFrame(stream)
	if err != nil {
		return nil, err
	}
	return &VideoFrame{m}, nil
}

// NewSubtitleFrame wraps an already-populated AVSubtitle - either decoded by
// Decoder, or built by the caller for Encoder.Encode - for the given stream.
func NewSubtitleFrame(stream int, sub *ff.AVSubtitle) *SubtitleFrame {
	return &SubtitleFrame{AVSubtitle: sub, stream: stream}
}

func (f *mediaFrame) Stream() int { return f.stream }

// SetStream reassigns the stream this frame is tagged as belonging to -
// used when the stream numbering a frame was decoded with doesn't match the
// numbering an output needs it encoded under (e.g. a transcoder, which
// extracts a subset of an input's streams into a densely, zero-based
// renumbered output).
func (f *mediaFrame) SetStream(stream int) { f.stream = stream }

// Close releases the frame's resources.
func (f *mediaFrame) Close() error {
	if f.AVFrame != nil {
		ff.AVUtil_frame_free(f.AVFrame)
		f.AVFrame = nil
	}
	return nil
}

func (f *SubtitleFrame) Stream() int { return f.stream }

// SetStream reassigns the stream this frame is tagged as belonging to - see
// mediaFrame.SetStream.
func (f *SubtitleFrame) SetStream(stream int) { f.stream = stream }

// Header returns the start of an ASS file, which has the styles of the subtitle's text,
// or is empty when it isn't known, or it's a picture
func (f *SubtitleFrame) Header() string { return f.header }

// SetHeader sets the header, which a decoder does
func (f *SubtitleFrame) SetHeader(header string) { f.header = header }

// Size returns the size of the video which the positions of the subtitle's pictures are
// in, or zeros when it isn't known
func (f *SubtitleFrame) Size() (width, height int) { return f.width, f.height }

// SetSize sets the size, which a decoder does
func (f *SubtitleFrame) SetSize(width, height int) { f.width, f.height = width, height }

// Time returns when the subtitle is shown, in its stream's own timestamps, which
// may not start at zero, and whether it's known
func (f *SubtitleFrame) Time() (time.Duration, bool) {
	if f.AVSubtitle == nil || f.PTS() == int64(ff.AV_NOPTS_VALUE) {
		return 0, false
	}
	return time.Duration(f.PTS())*time.Microsecond + time.Duration(f.StartDisplayTime())*time.Millisecond, true
}

// Duration returns how long the subtitle is shown for, and whether it's known. When
// it isn't, the subtitle is shown until the next one.
func (f *SubtitleFrame) Duration() (time.Duration, bool) {
	if f.AVSubtitle == nil {
		return 0, false
	}
	start, end := f.StartDisplayTime(), f.EndDisplayTime()
	if end <= start || end == math.MaxUint32 {
		return 0, false
	}
	return time.Duration(end-start) * time.Millisecond, true
}

// Close releases the subtitle's resources.
func (f *SubtitleFrame) Close() error {
	if f.AVSubtitle != nil {
		ff.AVSubtitle_free(f.AVSubtitle)
		f.AVSubtitle = nil
	}
	return nil
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// AllocateBuffers allocates sample/pixel data buffers for the frame based on
// its currently-set format fields (sample format, channel layout and number
// of samples for audio; width, height and pixel format for video).
func (f *mediaFrame) AllocateBuffers() error {
	return ff.AVUtil_frame_get_buffer(f.AVFrame, true)
}

// MakeWritable ensures the frame's data buffers are exclusively owned before
// mutating them in place. Needed before reusing the same Frame for a second
// call to Encoder.Encode, since the encoder may retain a reference to the
// buffer from the first call.
func (f *mediaFrame) MakeWritable() error {
	return ff.AVUtil_frame_make_writable(f.AVFrame)
}

// Metadata returns the frame's tags, which are what filters such as "ebur128" and
// "cropdetect" measure, or an empty map
func (f *mediaFrame) Metadata() map[string]string {
	result := make(map[string]string)
	for _, tag := range ff.AVUtil_dict_entries(f.AVFrame.Metadata()) {
		result[tag.Key()] = tag.Value()
	}
	return result
}

// Time returns when the frame is presented, in its stream's own timestamps, which
// may not start at zero, and whether it's known
func (f *mediaFrame) Time() (time.Duration, bool) {
	// The decoder's estimate is only for a frame without a pts. It's in the
	// timebase of the frame as it was decoded, which isn't its own any more
	// once it's been filtered or resampled
	ts, timebase := f.Pts(), f.TimeBase()
	if ts == int64(ff.AV_NOPTS_VALUE) {
		ts = f.BestEffortTs()
	}
	if ts == int64(ff.AV_NOPTS_VALUE) || timebase.Num() <= 0 || timebase.Den() <= 0 {
		return 0, false
	}
	return time.Duration(ff.AVUtil_rational_rescale_q(ts, timebase, ff.AVUtil_rational(1, int(time.Second)))), true
}

// realloc unreferences the frame's buffers, so it can be allocated again,
// keeping its timebase and pts. It returns a function which releases the
// old buffers, which are kept until then, as what's to be copied into the
// frame may be its own, such as a sub-image of its image.
func (f *mediaFrame) realloc() (func(), error) {
	release := func() {}
	if ff.AVUtil_frame_is_allocated(f.AVFrame) {
		old := ff.AVUtil_frame_alloc()
		if old == nil {
			return nil, gomedia.ErrInternalError.With("failed to allocate frame")
		}
		if err := ff.AVUtil_frame_ref(old, f.AVFrame); err != nil {
			ff.AVUtil_frame_free(old)
			return nil, err
		}
		release = func() { ff.AVUtil_frame_free(old) }
	}
	timebase, pts := f.TimeBase(), f.Pts()
	ff.AVUtil_frame_unref(f.AVFrame)
	f.SetTimeBase(timebase)
	f.SetPts(pts)
	return release, nil
}

// IncPts advances the frame's Pts by v.
func (f *mediaFrame) IncPts(v int64) {
	f.SetPts(f.Pts() + v)
}
