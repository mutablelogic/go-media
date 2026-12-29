package graph

import (
	"context"
	"fmt"
	"math"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	schema "github.com/mutablelogic/go-media/graph/schema"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// source reads the frames of a source's streams which are linked
type source struct {
	node    *Node
	pads    map[int]*sourcePad // By stream
	first   int                // The stream which starts first
	begin   time.Duration      // When it starts
	frames  chan frame.Frame   // Closed when it's stopped
	err     error              // Why it stopped, once frames is closed
	stop    context.CancelFunc
	decoder *reader.Decoder
	ended   bool // It was read to its end
}

// sourcePad is a source's stream, and the buffer source its frames go to
type sourcePad struct {
	pad      schema.Pad
	ctx      *ff.AVFilterContext
	timebase ff.AVRational // The buffer source's
	rate     ff.AVRational // Of video's frames, or 0/1 when it isn't known
	begin    time.Duration // The source's, which timestamps are from
	next     int64         // When the last frame ends, in the timebase
	closed   bool
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxFrames is how many frames a source reads before the graph needs them
const maxFrames = 8

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newSource(n *Node, sources map[schema.Pad]*ff.AVFilterContext) *source {
	s := &source{node: n, pads: make(map[int]*sourcePad), frames: make(chan frame.Frame, maxFrames), stop: func() {}}
	s.begin = math.MaxInt64
	for _, pad := range n.outputs {
		ctx := sources[pad.Pad]
		if ctx == nil {
			continue
		}
		index, _ := pad.Pad.Index()
		s.pads[index] = &sourcePad{pad: pad.Pad, ctx: ctx, timebase: ctx.OutputLink(0).TimeBase(), rate: n.reader.FrameRate(index)}
		if begin := n.reader.StartTime(index); begin < s.begin {
			s.first, s.begin = index, begin
		}
	}
	for _, p := range s.pads {
		p.begin = s.begin
	}
	return s
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// rewind seeks to the start of a source which a run has read. One which didn't
// end, such as a device, goes on from where it is when it can't seek.
func (s *source) rewind() error {
	if !s.node.ran {
		return nil
	}
	if err := reported(func() error { return s.node.reader.Seek(s.first, s.begin) }); err != nil && s.node.ended {
		return fmt.Errorf("the source ended when the graph ran, and can't be read from its start: %w", err)
	}
	return nil
}

// start reads frames in a goroutine, until the source ends or is stopped
func (s *source) start(ctx context.Context) {
	ctx, s.stop = context.WithCancel(ctx)
	if s.decoder, s.err = s.newDecoder(func(f frame.Frame) error {
		select {
		case s.frames <- f:
			return nil
		case <-ctx.Done():
			f.Close()
			return ctx.Err()
		}
	}); s.err != nil {
		close(s.frames)
		return
	}
	go func() {
		defer close(s.frames)
		s.err = s.node.reader.Decode(ctx, nil, s.decoder)
	}()
}

// newDecoder returns a decoder for the source's pads, which calls a function
// with each frame, which it owns
func (s *source) newDecoder(fn reader.FrameFn) (*reader.Decoder, error) {
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		ref, err := refFrame(f)
		if err != nil {
			return err
		}
		return fn(ref)
	})
	if err != nil {
		return nil, err
	}
	for index := range s.pads {
		if err := decoder.Add(index); err != nil {
			return nil, err
		}
	}
	return decoder, nil
}

// closePad stops decoding a pad's stream, as nothing takes its frames, and the
// source when it was the last
func (s *source) closePad(p *sourcePad) {
	p.closed = true
	if s.closed() {
		s.stop()
	} else if index, ok := p.pad.Index(); ok {
		s.decoder.Remove(index)
	}
}

func (s *source) closed() bool {
	for _, p := range s.pads {
		if !p.closed {
			return false
		}
	}
	return true
}

// prepare sets a frame's timestamp, from the source's start, and returns an
// error when it isn't in the format the graph was built for
func (p *sourcePad) prepare(f *ff.AVFrame) error {
	link := p.ctx.OutputLink(0)
	audio := link.Type() == ff.AVMEDIA_TYPE_AUDIO
	if audio {
		if got, want := f.SampleRate(), link.SampleRate(); got != want {
			return changed("sample rate", got, want)
		} else if got, want := f.SampleFormat(), link.SampleFormat(); got != want {
			return changed("sample format", ff.AVUtil_get_sample_fmt_name(got), ff.AVUtil_get_sample_fmt_name(want))
		}
		layout := link.ChannelLayout()
		if got, want := f.NumChannels(), layout.NumChannels(); got != want {
			return changed("number of channels", got, want)
		}
	} else if f.Width() != link.Width() || f.Height() != link.Height() {
		return changed("size", fmt.Sprintf("%dx%d", f.Width(), f.Height()), fmt.Sprintf("%dx%d", link.Width(), link.Height()))
	} else if got, want := f.PixFmt(), link.PixelFormat(); got != want {
		return changed("pixel format", ff.AVUtil_get_pix_fmt_name(got), ff.AVUtil_get_pix_fmt_name(want))
	}

	// The decoder's estimate, or when it has none, the end of the last frame
	pts, tick := p.next, int64(0)
	if ts := f.BestEffortTs(); ts != int64(ff.AV_NOPTS_VALUE) {
		begin := ff.AVUtil_rational_rescale_q(int64(p.begin), ff.AVUtil_rational(1, int(time.Second)), p.timebase)
		pts = ff.AVUtil_rational_rescale_q(ts, f.TimeBase(), p.timebase) - begin
		tick = ff.AVUtil_rational_rescale_q(1, f.TimeBase(), p.timebase) + 1
	}
	var duration int64
	if audio {
		// A container's timestamps may be less exact than samples are, such
		// as Matroska's milliseconds
		if delta := pts - p.next; p.next > 0 && delta >= -tick && delta <= tick {
			pts = p.next
		}
		duration = int64(f.NumSamples())
	} else if duration = ff.AVUtil_rational_rescale_q(f.Duration(), f.TimeBase(), p.timebase); duration <= 0 {
		duration = 1
		if p.rate.Num() > 0 {
			duration = max(1, ff.AVUtil_rational_rescale_q(1, ff.AVUtil_rational_invert(p.rate), p.timebase))
		}
	}
	f.SetPts(pts)
	f.SetTimeBase(p.timebase)
	f.SetDuration(duration)
	p.next = pts + duration
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

func changed(what string, got, want any) error {
	return gomedia.ErrNotImplemented.Withf("the stream's %s changed from %v to %v", what, want, got)
}

// refFrame returns another reference to a frame's buffers
func refFrame(f frame.Frame) (frame.Frame, error) {
	var result frame.Frame
	var err error
	if _, ok := f.(*frame.VideoFrame); ok {
		result, err = frame.NewVideoFrame(f.Stream())
	} else {
		result, err = frame.NewAudioFrame(f.Stream())
	}
	if err != nil {
		return nil, err
	}
	if err := ff.AVUtil_frame_ref(avframe(result), avframe(f)); err != nil {
		result.Close()
		return nil, err
	}
	return result, nil
}
