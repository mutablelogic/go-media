package graph

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// source reads the frames of a source's streams which are linked
type source struct {
	node      *Node
	device    *hardware.Device   // Which some of its pads have frames on
	pads      map[int]*sourcePad // By stream
	first     int                // The stream which starts first
	start     time.Duration      // When it starts
	clock     *clock
	frames    chan frame.Frame // Closed when it's stopped
	queue     *liveQueue       // In place of frames, for one which can't wait
	generator *generator       // In place of frames, for a filter with no inputs
	taken     frame.Frame      // The next, when it was taken to look at
	err       error            // Why it stopped, once there are no more frames
	stop      context.CancelFunc
	decoder   *reader.Decoder
	ended     bool // It was read to its end
}

// sourcePad is a source's stream, and the buffer source its frames go to
type sourcePad struct {
	pad      schema.Pad
	ctx      *ff.AVFilterContext
	timebase ff.AVRational         // The buffer source's
	rate     ff.AVRational         // Of video's frames, or 0/1 when it isn't known
	clock    *clock                // The source's
	next     int64                 // When the last frame ends, in the timebase
	pool     *ff.AVBufferRef       // Of frames on a device, which the build has, or nil
	convert  *writer.Resampler     // For frames which a decoder didn't have on the device
	par      *ff.AVCodecParameters // What it converts them to
	upright  bool                  // The graph turns its frames, so their display matrix isn't theirs
	closed   bool
}

// clock is when timestamps are from, which is the earliest start of the sources
// which have it. That's the time of its first frame for one which is live, and
// may have started long before the graph runs, or doesn't say when it starts.
type clock struct {
	begin   time.Duration
	set     bool
	end     time.Duration // Of the frames before it's set, which have no timestamp
	waiting []*source     // Those whose first frame it needs
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxFrames is how many frames a source reads before the graph needs them
const maxFrames = 8

// nanoseconds is the timebase of a time.Duration
var nanoseconds = ff.AVUtil_rational(1, int(time.Second))

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newSource(b *build, n *Node, shared *clock) *source {
	s := &source{node: n, pads: make(map[int]*sourcePad), frames: make(chan frame.Frame, maxFrames), stop: func() {}}
	s.start = math.MaxInt64
	s.clock = new(clock)
	if n.shared {
		s.clock = shared
	}
	if n.live {
		s.queue = newLiveQueue()
	}
	unknown := false // Whether a stream doesn't say when it starts
	for _, pad := range n.outputs {
		ctx := b.sources[pad.Pad]
		if ctx == nil {
			continue
		}
		index, _ := pad.Pad.Index()
		s.pads[index] = &sourcePad{pad: pad.Pad, ctx: ctx, timebase: ctx.OutputLink(0).TimeBase(), rate: n.reader.FrameRate(index), clock: s.clock, upright: b.upright[pad.Pad] != nil, pool: b.pools[pad.Pad]}
		if !n.reader.HasStartTime(index) {
			unknown = true
		} else if start := n.reader.StartTime(index); start < s.start {
			s.first, s.start = index, start
		}
	}
	if len(s.pads) == 0 {
		return s
	} else if len(s.onDevice()) > 0 {
		s.device = b.device
	}

	// The clock begins at its earliest known start, or its first frame
	if n.live || unknown {
		s.clock.waiting = append(s.clock.waiting, s)
	}
	if s.start == math.MaxInt64 {
		s.first, s.start = slices.Min(slices.Collect(maps.Keys(s.pads))), 0
	} else if !n.live {
		s.clock.earliest(s.start)
	}
	return s
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// earliest sets when the clock begins, unless it's earlier already
func (c *clock) earliest(start time.Duration) {
	if !c.set || start < c.begin {
		c.begin, c.set = start, true
	}
}

// from returns a timestamp from when the clock begins
func (c *clock) from(ts int64, in, out ff.AVRational) int64 {
	return ff.AVUtil_rational_rescale_q(ts, in, out) - ff.AVUtil_rational_rescale_q(int64(c.begin), nanoseconds, out)
}

// wait waits for the first frame of each source which the clock needs, and
// returns false when it's cancelled before they have one
func (c *clock) wait(ctx context.Context) bool {
	for len(c.waiting) > 0 {
		if begin, ok := c.waiting[0].firstTime(ctx); ok {
			c.earliest(begin)
		}
		if ctx.Err() != nil {
			return false
		}
		c.waiting = c.waiting[1:]
	}
	return true
}

// rewind seeks to the start of a source which a run has read. A live
// source which didn't end goes on from where it is, as does one which can't
// seek.
func (s *source) rewind(ctx context.Context) error {
	if !s.node.ran || (s.node.live && !s.node.ended) {
		return nil
	}
	if err := reported(func() error { return s.node.reader.Seek(ctx, s.first, s.start) }); err != nil && s.node.ended {
		return fmt.Errorf("the source ended when the graph ran, and can't be read from its start: %w", err)
	}
	return nil
}

// run reads frames in a goroutine, until the source ends or is stopped
func (s *source) run(ctx context.Context) {
	if s.generator != nil {
		return
	}
	ctx, s.stop = context.WithCancel(ctx)
	push, end := func(f frame.Frame) error {
		select {
		case s.frames <- f:
			return nil
		case <-ctx.Done():
			f.Close()
			return ctx.Err()
		}
	}, func() { close(s.frames) }
	if s.queue != nil {
		// Read without waiting
		push, end = func(f frame.Frame) error {
			s.queue.push(f, time.Now())
			return nil
		}, s.queue.close
	}
	if s.decoder, s.err = s.newDecoder(push); s.err != nil {
		end()
		return
	}
	go func() {
		defer end()
		s.err = s.node.reader.Decode(ctx, nil, s.decoder)
	}()
}

// take waits for the source's next frame, which the caller then owns, and
// returns false when there are no more, or it's cancelled
func (s *source) take(ctx context.Context) (frame.Frame, bool) {
	if f := s.taken; f != nil {
		s.taken = nil
		return f, true
	} else if s.queue != nil {
		return s.queue.pop(ctx)
	}
	select {
	case <-ctx.Done():
		return nil, false
	case f, ok := <-s.frames:
		return f, ok
	}
}

// firstTime waits for the source's first frame, and returns its timestamp, or
// false when there's none. A live one may be left out before it's taken.
func (s *source) firstTime(ctx context.Context) (time.Duration, bool) {
	if s.queue != nil {
		return s.queue.start(ctx)
	}
	f, ok := s.take(ctx)
	if !ok {
		return 0, false
	}
	s.taken = f
	return frameTime(f)
}

// newDecoder returns a decoder for the source's pads, which calls a function
// with each frame, which it owns
func (s *source) newDecoder(fn reader.FrameFn) (*reader.Decoder, error) {
	var opts []reader.DecoderOpt
	if s.device != nil {
		extra := extraFrames
		if s.queue != nil {
			extra = extraLive
		}
		opts = append(opts, reader.WithHardware(s.device, s.onDevice()...), reader.WithExtraFrames(extra))
	}
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		ref, err := refFrame(f)
		if err != nil {
			return err
		}
		return fn(ref)
	}, opts...)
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

// onDevice returns the streams whose frames are on a device
func (s *source) onDevice() []int {
	var result []int
	for index, p := range s.pads {
		if p.pool != nil {
			result = append(result, index)
		}
	}
	return result
}

// closePad stops decoding a pad's stream, as nothing takes its frames, and the
// source when it was the last
func (s *source) closePad(p *sourcePad) {
	p.closed = true
	if s.closed() {
		s.stop()
	} else if index, ok := p.pad.Index(); ok && s.decoder != nil {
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

	if p.upright {
		ff.AVUtil_frame_remove_side_data(f, ff.AV_FRAME_DATA_DISPLAYMATRIX)
	}

	// The decoder's estimate, or when it has none, the end of the last frame
	pts, tick := p.next, int64(0)
	if ts := f.BestEffortTs(); ts != int64(ff.AV_NOPTS_VALUE) {
		pts = p.from(ts, f.TimeBase())
		tick = ff.AVUtil_rational_rescale_q(1, f.TimeBase(), p.timebase) + 1
	}
	if audio {
		// A container's timestamps may be less exact than samples are, such
		// as Matroska's milliseconds
		if delta := pts - p.next; p.next > 0 && delta >= -tick && delta <= tick {
			pts = p.next
		}
	}
	duration := p.duration(f)
	f.SetPts(pts)
	f.SetTimeBase(p.timebase)
	f.SetDuration(duration)
	p.ended(pts + duration)
	return nil
}

// duration returns how long a frame is, in the pad's timebase
func (p *sourcePad) duration(f *ff.AVFrame) int64 {
	if samples := f.NumSamples(); samples > 0 {
		return ff.AVUtil_rational_rescale_q(int64(samples), ff.AVUtil_rational(1, f.SampleRate()), p.timebase)
	} else if duration := ff.AVUtil_rational_rescale_q(f.Duration(), f.TimeBase(), p.timebase); duration > 0 {
		return duration
	} else if p.rate.Num() > 0 {
		return max(1, ff.AVUtil_rational_rescale_q(1, ff.AVUtil_rational_invert(p.rate), p.timebase))
	}
	return 1
}

// ended sets when the pad's last frame ends, in its timebase
func (p *sourcePad) ended(at int64) {
	p.next = at
	if !p.clock.set {
		p.clock.end = max(p.clock.end, time.Duration(ff.AVUtil_rational_rescale_q(at, p.timebase, nanoseconds)))
	}
}

// from returns a timestamp from when the clock begins, in the pad's timebase.
// When the first frame had no timestamp, the clock begins so that the first
// which has one follows the frames before it, from any pad.
func (p *sourcePad) from(ts int64, timebase ff.AVRational) int64 {
	if !p.clock.set {
		at := ff.AVUtil_rational_rescale_q(ts, timebase, nanoseconds)
		p.clock.earliest(time.Duration(at) - p.clock.end)
	}
	return p.clock.from(ts, timebase, p.timebase)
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
