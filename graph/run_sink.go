package graph

import (
	"math"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// sink passes the frames of a target's pad to its writer or function
type sink struct {
	node     *Node
	index    int // The pad's, and the writer's stream
	ctx      *ff.AVFilterContext
	timebase ff.AVRational // The encoder's
	next     int64         // After the last frame, in the timebase
	started  bool          // It has had a frame
	at       float64       // When the last frame starts, in seconds
	ended    bool
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxEarly is how much earlier than the end of the last a video frame may be,
// as a proportion of a frame, or it's left out, and how much later, or there's
// a gap. More than half, so that timestamps which aren't exact don't leave a
// frame out and then have a gap.
const maxEarly = 0.6

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// write passes a frame to the target. A writer's encoder is given it as it is,
// as the graph's frames are in the format of its profile, and not by
// writer.Encode, which numbers frames without their timestamps.
func (s *sink) write(f frame.Frame, raw *ff.AVFrame) error {
	if s.node.writer == nil {
		if video, ok := f.(*frame.VideoFrame); ok && raw.Linesize(0) < 0 {
			return s.forwards(video)
		}
		return s.node.fn(f)
	}
	if video, ok := f.(*frame.VideoFrame); ok {
		if !s.retimeVideo(raw) {
			return nil
		}
		taken, closeTaken, err := s.inEncoder(video)
		if err != nil {
			return err
		}
		defer closeTaken()
		f, raw = taken, taken.AVFrame

		// The encoder chooses which are keyframes
		raw.SetPictType(ff.AV_PICTURE_TYPE_NONE)
	} else {
		s.retimeAudio(raw)
	}
	return reported(func() error { return s.node.writer.Encoder.Encode(f) })
}

// forwards calls the target's function with a copy of a frame whose rows are stored
// backwards, as "vflip" makes them, which Go can't have as an image or bytes
func (s *sink) forwards(f *frame.VideoFrame) error {
	dst, err := frame.NewVideoFrame(f.Stream())
	if err != nil {
		return err
	}
	defer dst.Close()
	dst.SetPixFmt(f.PixFmt())
	dst.SetWidth(f.Width())
	dst.SetHeight(f.Height())
	if err := dst.AllocateBuffers(); err != nil {
		return err
	} else if err := ff.AVUtil_frame_copy(dst.AVFrame, f.AVFrame); err != nil {
		return err
	} else if err := ff.AVUtil_frame_copy_props(dst.AVFrame, f.AVFrame); err != nil {
		return err
	}
	return s.node.fn(dst)
}

// retimeVideo sets a frame's timestamp in the encoder's timebase, one of which
// is a frame, and returns false when it's too close to the last
func (s *sink) retimeVideo(f *ff.AVFrame) bool {
	pts := s.next
	if f.Pts() != int64(ff.AV_NOPTS_VALUE) {
		at := float64(f.Pts()) * ff.AVUtil_rational_q2d(f.TimeBase()) / ff.AVUtil_rational_q2d(s.timebase)
		if delta := at - float64(s.next); s.started && delta < -maxEarly {
			return false
		} else if !s.started || delta > maxEarly {
			pts = int64(math.Round(at))
		}
	}
	f.SetDuration(max(1, ff.AVUtil_rational_rescale_q(f.Duration(), f.TimeBase(), s.timebase)))
	f.SetPts(pts)
	f.SetTimeBase(s.timebase)
	s.next, s.started = pts+1, true
	return true
}

// retimeAudio sets a frame's timestamp in the encoder's timebase, which is a
// sample. It isn't before the end of the last.
func (s *sink) retimeAudio(f *ff.AVFrame) {
	pts := s.next
	if f.Pts() != int64(ff.AV_NOPTS_VALUE) {
		if at := ff.AVUtil_rational_rescale_q(f.Pts(), f.TimeBase(), s.timebase); !s.started || at > pts {
			pts = at
		}
	}
	f.SetDuration(int64(f.NumSamples()))
	f.SetPts(pts)
	f.SetTimeBase(s.timebase)
	s.next, s.started = pts+int64(f.NumSamples()), true
}
