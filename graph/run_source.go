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
	node   *Node
	pads   map[int]*sourcePad // By stream
	first  int                // The stream which starts first
	start  time.Duration      // When it starts
	frames chan frame.Frame   // Closed when it's stopped
	err    error              // Why it stopped, once frames is closed
	stop   context.CancelFunc
	ended  bool // It was read to its end
}

// sourcePad is a source's stream, and the buffer source its frames go to
type sourcePad struct {
	pad      schema.Pad
	ctx      *ff.AVFilterContext
	timebase ff.AVRational // The buffer source's
	rate     ff.AVRational // Of video's frames, or 0/1 when it isn't known
	clock    *clock        // The source's
	next     int64         // When the last frame ends, in the timebase
	closed   bool
}

// clock is when timestamps are from. It's the earliest start of the sources
// which have it, or the first frame's, when one of them is live, and may have
// started long before the graph runs, or doesn't say when it starts.
type clock struct {
	begin time.Duration
	set   bool
	first bool // It's the first frame's
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxFrames is how many frames a source reads before the graph needs them
const maxFrames = 8

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newSource(n *Node, sources map[schema.Pad]*ff.AVFilterContext, shared *clock) *source {
	s := &source{node: n, pads: make(map[int]*sourcePad), frames: make(chan frame.Frame, maxFrames), stop: func() {}}
	s.start = math.MaxInt64
	from := new(clock)
	if n.shared {
		from = shared
	}
	for _, pad := range n.outputs {
		ctx := sources[pad.Pad]
		if ctx == nil {
			continue
		}
		index, _ := pad.Pad.Index()
		s.pads[index] = &sourcePad{pad: pad.Pad, ctx: ctx, timebase: ctx.OutputLink(0).TimeBase(), rate: n.reader.FrameRate(index), clock: from}
		if start := n.reader.StartTime(index); n.reader.HasStartTime(index) && start < s.start {
			s.first, s.start = index, start
		} else if len(s.pads) == 1 {
			s.first = index
		}
	}
	unknown := s.start == math.MaxInt64
	if unknown {
		s.start = 0
	}
	if len(s.pads) > 0 {
		from.add(s.start, n.live || unknown)
	}
	return s
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// add adds a source which has the clock, and when it starts, or whether that's
// at its first frame
func (c *clock) add(start time.Duration, first bool) {
	if c.first = c.first || first; c.first {
		c.set = false
	} else if !c.set || start < c.begin {
		c.begin, c.set = start, true
	}
}

// from returns a timestamp from when the clock begins, which may be at the
// first
func (c *clock) from(ts int64, in, out ff.AVRational) int64 {
	ns := ff.AVUtil_rational(1, int(time.Second))
	if !c.set {
		c.begin, c.set = time.Duration(ff.AVUtil_rational_rescale_q(ts, in, ns)), true
	}
	return ff.AVUtil_rational_rescale_q(ts, in, out) - ff.AVUtil_rational_rescale_q(int64(c.begin), ns, out)
}

// rewind seeks to the start of a source which a run has read. A live
// source which didn't end goes on from where it is, as does one which can't
// seek.
func (s *source) rewind() error {
	if !s.node.ran || (s.node.live && !s.node.ended) {
		return nil
	}
	if err := reported(func() error { return s.node.reader.Seek(s.first, s.start) }); err != nil && s.node.ended {
		return fmt.Errorf("the source ended when the graph ran, and can't be read from its start: %w", err)
	}
	return nil
}

// run reads frames in a goroutine, until the source ends or is stopped
func (s *source) run(ctx context.Context) {
	ctx, s.stop = context.WithCancel(ctx)

	// Pass a frame to the graph, which waits until it has room
	send := func(f frame.Frame) error {
		select {
		case s.frames <- f:
			return nil
		case <-ctx.Done():
			f.Close()
			return ctx.Err()
		}
	}
	if !s.node.live {
		go func() {
			defer close(s.frames)
			s.err = s.decode(ctx, send)
		}()
		return
	}

	// Read without waiting, and pass frames from the queue
	queue := newLiveQueue()
	go func() {
		defer queue.close()
		s.err = s.decode(ctx, func(f frame.Frame) error {
			queue.push(f, time.Now())
			return nil
		})
	}()
	go func() {
		defer close(s.frames)
		for f, ok := queue.pop(); ok; f, ok = queue.pop() {
			send(f) // Closes the frame when the source is stopped
		}
	}()
}

// decode calls a function with each frame, which it owns
func (s *source) decode(ctx context.Context, fn reader.FrameFn) error {
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		ref, err := refFrame(f)
		if err != nil {
			return err
		}
		return fn(ref)
	})
	if err != nil {
		return err
	}
	for index := range s.pads {
		if err := decoder.Add(index); err != nil {
			return err
		}
	}
	return s.node.reader.Decode(ctx, nil, decoder)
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
		pts = p.clock.from(ts, f.TimeBase(), p.timebase)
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
