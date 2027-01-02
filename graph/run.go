package graph

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"syscall"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// run is a graph which is running. The FFmpeg graph is only used from the
// goroutine which runs it.
type run struct {
	cancel  context.CancelFunc
	done    chan struct{} // Closed when it's ended
	build   *build
	state   state
	sources []*source
	sinks   []*sink

	stopped  bool      // A target's function ended it, before the graph did
	deadline time.Time // When to stop passing on frames, once it's cancelled
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// flushTime is how long a graph which is cancelled has to pass on the frames
// in it, as a filter such as "loop" may make them without end
const flushTime = 2 * time.Second

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Run passes frames from the graph's sources, through its filters, to its
// targets, until the sources end, or every target has: a target ends when its
// filters do, as with "trim", or its function returns io.EOF. The graph is
// validated first.
//
// Timestamps start at zero, from the start of each source, or of the first of
// those with WithSharedClock. A device starts at its first frame. Video is encoded
// at the timestamps which the graph gives its frames, to the nearest one of
// the profile's frame rate, and a frame which is too close to the last is left
// out.
//
// When the context is cancelled, the sources stop, the frames in the graph
// are passed to the targets, and the context's error is returned. Any other
// error stops the graph, and has the name of the node it's from. A reader which
// is waiting for its input, or a writer for its output to open, such as on a
// network, is stopped. One which is writing or completing its output isn't.
//
// A filter with no inputs, such as "testsrc2", is also a source, which keeps
// its own timestamps, and may not end: the graph then runs until it's
// cancelled, or its targets end. When the graph has a filter which sends
// commands to others, such as "sendcmd", FFmpeg runs it until a target has a
// frame, so cancelling waits for one, and the frames in the graph aren't
// passed on.
//
// When it's cancelled, and the output is complete, the error is ctx.Err() itself.
// Any other error, such as from completing a file, is joined to it, so a program
// which is stopped by cancelling it has an error to report when they're not equal.
//
// Writers are closed when the graph stops, so their output is complete. To run
// it again, replace the targets which have writers: a source is read from its
// start, which is an error when it ended and can't seek. A live one goes on, unless
// it was stopped while it waited for its input, which is an error.
//
// A source is read as the graph needs it, except for a device, or one with
// WithLive, which doesn't wait: when the graph is more than a second behind,
// its oldest frames are left out, or sooner when they're read much faster than
// they play, and take too much memory.
//
// The graph can't be changed, or validated, while it runs. A target's function
// is called from the goroutine Run is called from, and doesn't keep the frame.
func (g *Graph) Run(ctx context.Context) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := g.lookAhead(ctx, cancel); err != nil {
		return err
	}
	r, err := g.start(cancel)
	if err != nil {
		return err
	}

	// Also when a target's writer or function panics
	opened := false
	defer func() {
		if !opened {
			g.end(r)
		} else if err := g.stop(r); err != nil {
			result = errors.Join(result, err)
		}
	}()

	// Without the graph's lock, so that Close can cancel it
	if err := r.open(ctx); err != nil {
		return err
	}
	opened = true
	return r.loop(ctx)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// lookAhead finds how the video of each source is turned, and its color, which may wait for a network,
// so it's without the graph's lock, and Close can cancel it
func (g *Graph) lookAhead(ctx context.Context, cancel context.CancelFunc) error {
	g.mu.Lock()
	if err := g.checkRunning(); err != nil {
		g.mu.Unlock()
		return err
	}
	links, nodes := slices.Clone(g.schema.Links), maps.Clone(g.nodes)
	r := &run{cancel: cancel, done: make(chan struct{})}
	g.run = r
	g.mu.Unlock()

	var stopped *Node
	defer func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		if stopped != nil {
			// The next run seeks to its start
			stopped.ran = true
		}
		g.run = nil
		close(r.done)
	}()
	for _, link := range links {
		n := nodes[link.From.Node]
		if n == nil || n.reader == nil {
			continue
		}
		index, ok := link.From.Index()
		if !ok {
			continue
		}
		stream := n.reader.Streams()[index]
		if stream == nil || n.stored && !profile.NewColor(stream.Par()).IsHDR() {
			continue
		}
		if err := n.reader.LookAhead(ctx, index); ctx.Err() != nil {
			stopped = n
			return ctx.Err()
		} else if err != nil {
			return nodeError(n.node.Name, err)
		}
	}
	return ctx.Err()
}

// start builds the graph, which is then running
func (g *Graph) start(cancel context.CancelFunc) (*run, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if err := g.checkRunning(); err != nil {
		return nil, err
	}

	v := new(schema.Validation)
	g.checkStructure(v)
	if len(v.Problems) > 0 {
		return nil, v.Err()
	}
	if g.writesFiles() {
		// Before a filter replaces its file, as the encoders may not open
		if g.check(v); len(v.Problems) > 0 {
			return nil, v.Err()
		}
	}
	b := newChecked(&g.state, g.threads, false, v)
	if b == nil {
		return nil, v.Err()
	}

	g.run = &run{cancel: cancel, done: make(chan struct{}), build: b, state: g.state}
	return g.run, nil
}

// stop completes the output, stops the sources, and frees the graph
func (g *Graph) stop(r *run) error {
	// Complete the output before waiting for the sources
	result := r.closeTargets()
	r.stopSources()
	g.mu.Lock()
	for _, s := range r.sources {
		s.node.ran, s.node.ended = true, s.ended
	}
	g.mu.Unlock()
	g.end(r)
	return result
}

// end frees a run, after which the graph isn't running
func (g *Graph) end(r *run) {
	r.build.release()
	r.build.close()

	g.mu.Lock()
	defer g.mu.Unlock()
	g.run = nil
	close(r.done)
}

// open makes the sources and sinks, with the sources at their start, then
// opens the writers, unless it's cancelled
func (r *run) open(ctx context.Context) error {
	shared := new(clock)
	for _, n := range r.state.list() {
		if r.build.generators[n.node.Name] != nil {
			r.sources = append(r.sources, newGenerated(r.build, n))
		}
		if n.node.Type != schema.NodeSource {
			continue
		}
		s := newSource(r.build, n, shared)
		if len(s.pads) == 0 {
			continue
		} else if err := s.rewind(ctx); err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return cerr
			}
			return nodeError(n.node.Name, err)
		}
		r.sources = append(r.sources, s)
	}
	for _, n := range r.state.list() {
		if n.node.Type != schema.NodeTarget {
			continue
		}
		if err := r.openTarget(ctx, n); err != nil {
			// The writers which were opened can't be opened again
			if cerr := ctx.Err(); cerr != nil {
				err = cerr
			} else {
				err = nodeError(n.node.Name, err)
			}
			if cerr := r.closeTargets(); cerr != nil {
				return errors.Join(err, cerr)
			}
			return err
		}
	}
	return nil
}

func (r *run) openTarget(ctx context.Context, n *Node) error {
	profiles := make(map[int]profile.Profile)
	var sinks []*sink
	for _, link := range r.state.schema.Links {
		if link.To.Node != n.node.Name {
			continue
		}
		index, _ := link.To.Index()
		s := &sink{node: n, index: index, ctx: r.build.sinks[link.To]}
		if e := r.build.targets[link.To]; e != nil {
			profiles[index] = e.profile
			if tb := e.profile.TimeBase(); tb != nil {
				s.timebase = *tb
			}
		}
		sinks = append(sinks, s)
	}
	if n.writer != nil && n.open {
		// It's closed when there's an error
		if err := reported(func() error { return n.writer.Open(ctx, profiles) }); err != nil {
			return err
		}
	}
	for _, s := range sinks {
		// An encoder may only take frames of a number of samples
		if n.writer != nil && ff.AVBufferSink_get_type(s.ctx) == ff.AVMEDIA_TYPE_AUDIO {
			if size := n.writer.FrameSize(s.index); size > 0 {
				ff.AVBufferSink_set_frame_size(s.ctx, uint(size))
			}
		}
	}
	r.sinks = append(r.sinks, sinks...)
	return nil
}

// loop passes frames through the graph
func (r *run) loop(ctx context.Context) error {
	for _, s := range r.sources {
		s.run(ctx)
	}
	for {
		if err := ctx.Err(); err != nil {
			if ferr := r.flush(); ferr != nil {
				return errors.Join(err, ferr)
			}
			return err
		}

		// Ask for a frame for the target which is furthest behind
		ended, waiting, err := r.request()
		if err != nil {
			return err
		} else if ended || r.targetsEnded() {
			if ctx.Err() != nil {
				continue
			}
			return nil
		} else if !waiting {
			continue
		}
		if err := r.read(ctx); err != nil {
			return err
		}
	}
}

// request runs the graph until a sink has a frame, and passes on those which
// the sinks have. It returns whether every sink has ended, and whether the
// graph is waiting for a frame from a source.
func (r *run) request() (ended, waiting bool, err error) {
	// FFmpeg asks for frames for every sink, so once a target has ended, ask
	// for one which hasn't
	next := r.oldest()
	err = r.build.call(func() error {
		if next != nil {
			return ff.AVBufferSink_get_frame_flags(next.ctx, nil, ff.AV_BUFFERSINK_FLAG_PEEK)
		}
		return ff.AVFilterGraph_request_oldest(r.build.graph)
	})
	switch {
	case errors.Is(err, io.EOF):
		ended = next == nil
	case errors.Is(err, syscall.EAGAIN):
		waiting = true
	case err != nil:
		return false, false, err
	}
	return ended, waiting, r.drain()
}

// oldest returns the sink which is furthest behind, of those which haven't
// ended, once a target has ended before the graph did, or nil
func (r *run) oldest() *sink {
	var result *sink
	if r.stopped {
		for _, s := range r.sinks {
			if !s.ended && (result == nil || s.at < result.at) {
				result = s
			}
		}
	}
	return result
}

// drain passes the frames which the sinks have to the targets, until the
// deadline when it's cancelled
func (r *run) drain() error {
	for _, s := range r.sinks {
		for r.deadline.IsZero() || time.Now().Before(r.deadline) {
			ok, err := r.next(s)
			if err != nil {
				return err
			} else if !ok {
				break
			}
		}
	}
	return nil
}

// next passes a frame which a sink has to its target, and returns whether it
// had one
func (r *run) next(s *sink) (bool, error) {
	f, err := r.build.frame(s.ctx, s.index, ff.AV_BUFFERSINK_FLAG_NO_REQUEST)
	if errors.Is(err, io.EOF) {
		if s.node.shortest && !s.ended {
			r.endTarget(s.node)
		}
		s.ended = true
		return false, nil
	} else if errors.Is(err, syscall.EAGAIN) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer f.Close()
	raw := avframe(f)

	// A target which has ended takes no more, but the graph may make them
	if s.ended {
		return true, nil
	}
	raw.SetTimeBase(ff.AVBufferSink_get_time_base(s.ctx))
	if raw.Pts() != int64(ff.AV_NOPTS_VALUE) {
		s.at = float64(raw.Pts()) * ff.AVUtil_rational_q2d(raw.TimeBase())
	}
	if err := s.write(f, raw); errors.Is(err, io.EOF) {
		r.endTarget(s.node)
	} else if err != nil {
		return false, nodeError(s.node.node.Name, err)
	}
	return true, nil
}

// endTarget ends a target before the graph does, so it takes no more frames
func (r *run) endTarget(n *Node) {
	for _, s := range r.sinks {
		if s.node == n {
			s.ended = true
		}
	}
	r.stopped = true
	r.stopUnused()
}

// stopUnused stops reading the sources' pads which only go to targets which
// have ended, as they may be waiting for frames when the others aren't
func (r *run) stopUnused() {
	for _, s := range r.sources {
		for _, p := range s.pads {
			if p.closed {
				continue
			} else if found, active := r.reaches(p.pad, make(map[string]bool)); found && !active {
				s.closePad(p)
			}
		}
	}
}

// reaches returns whether frames from a pad go to any sink, and to any which
// hasn't ended, through filters which it hasn't seen
func (r *run) reaches(pad schema.Pad, seen map[string]bool) (found, active bool) {
	for _, link := range r.state.schema.Links {
		if link.From != pad {
			continue
		}
		for _, s := range r.sinks {
			if link.To == schema.NewPad(s.node.node.Name, s.index) {
				found, active = true, active || !s.ended
			}
		}
		if seen[link.To.Node] {
			continue
		}
		seen[link.To.Node] = true
		for _, output := range r.state.nodes[link.To.Node].outputs {
			f, a := r.reaches(output.Pad, seen)
			found, active = found || f, active || a
		}
	}
	return found, active
}

// targetsEnded returns whether there are targets, and all of them have ended
func (r *run) targetsEnded() bool {
	return len(r.sinks) > 0 && !slices.ContainsFunc(r.sinks, func(s *sink) bool { return !s.ended })
}

// read adds a frame to the graph, from the source whose frames it has asked
// for most, or closes the source's pads at its end
func (r *run) read(ctx context.Context) error {
	var from *source
	var most uint
	for _, s := range r.sources {
		for _, p := range s.pads {
			if p.closed {
				continue
			}
			if requests := ff.AVBufferSrc_get_nb_failed_requests(p.ctx); from == nil || requests > most {
				from, most = s, requests
			}
		}
	}
	if from == nil {
		return gomedia.ErrInternalError.With("the graph is waiting for frames, and its sources have ended")
	}

	if from.generator != nil {
		return r.generate(from)
	}

	// Its timestamps may depend on when other sources start
	if !from.clock.wait(ctx) {
		return nil
	}
	f, ok := from.take(ctx)
	if ok {
		defer f.Close()
		return r.add(from, f)
	} else if ctx.Err() != nil {
		return nil
	} else if from.err != nil {
		return nodeError(from.node.node.Name, from.err)
	}
	from.ended = true
	return r.closePads(from)
}

// add adds a source's frame to the graph
func (r *run) add(s *source, f frame.Frame) error {
	p, raw := s.pads[f.Stream()], avframe(f)
	if p == nil || p.closed || raw == nil {
		return nil
	}
	if p.pool != nil {
		video, err := p.settle(f.(*frame.VideoFrame))
		if err != nil {
			return nodeError(s.node.node.Name, err)
		} else if raw = video.AVFrame; video != f {
			defer video.Close()
		}
	}
	if s.generator != nil {
		p.generated(raw)
	} else if err := p.prepare(raw); err != nil {
		return nodeError(s.node.node.Name, err)
	}
	err := r.build.call(func() error {
		return ff.AVBufferSrc_add_frame_flags(p.ctx, raw, ff.AV_BUFFERSRC_FLAG_PUSH)
	})
	if errors.Is(err, io.EOF) {
		// The filters it's linked to have ended, such as "trim"
		s.closePad(p)
		return nil
	}
	return err
}

// closePads ends each of a source's pads
func (r *run) closePads(s *source) error {
	for _, p := range s.pads {
		if err := r.closePad(p); err != nil {
			return err
		}
	}
	return nil
}

// closePad ends a source's pad, unless it has
func (r *run) closePad(p *sourcePad) error {
	if p.closed {
		return nil
	}
	p.closed = true
	err := r.build.call(func() error {
		return ff.AVBufferSrc_close(p.ctx, p.next, ff.AV_BUFFERSRC_FLAG_PUSH)
	})
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// flush ends the sources, and passes the frames which are in the graph to the
// targets
func (r *run) flush() error {
	r.deadline = time.Now().Add(flushTime)
	for _, s := range r.sources {
		if err := r.closePads(s); err != nil {
			return err
		}
	}
	if err := r.drain(); err != nil {
		return err
	}

	// A filter with no inputs which is in the graph doesn't end
	if slices.ContainsFunc(r.state.list(), func(n *Node) bool {
		return n.isGenerator() && r.build.generators[n.node.Name] == nil
	}) {
		return nil
	}
	for time.Now().Before(r.deadline) {
		if ended, waiting, err := r.request(); ended || waiting || err != nil || r.targetsEnded() {
			return err
		}
	}
	return nil
}

// closeTargets closes the targets' writers, which completes their output
func (r *run) closeTargets() error {
	var result error
	for _, s := range r.sinks {
		if n := s.node; n.writer != nil && !n.writer.Closed() {
			if err := reported(n.writer.Close); err != nil {
				result = errors.Join(result, nodeError(n.node.Name, err))
			}
		}
	}
	return result
}

func (r *run) stopSources() {
	for _, s := range r.sources {
		s.stop()
	}
	for _, s := range r.sources {
		if s.generator != nil {
			continue
		}
		for f, ok := s.take(context.Background()); ok; f, ok = s.take(context.Background()) {
			f.Close()
		}

		for _, p := range s.pads {
			p.close()
		}

		// It may have been read to its end before the graph stopped
		s.ended = s.ended || s.err == nil
	}
}

// call calls a function which uses the graph, and when it returns an error,
// returns what FFmpeg logged, with the node whose filter logged it. The end of
// the frames, and waiting for more, are returned as they are.
func (b *build) call(fn func() error) error {
	var err error
	lines := ff.AVUtil_log_capture(ff.AV_LOG_ERROR, func() { err = fn() })
	if err == nil {
		return nil
	}
	var code ff.AVError
	if errors.As(err, &code) && code == ff.AVERROR_EOF {
		return io.EOF
	} else if errors.As(err, &code) && code.IsEAGAIN() {
		return syscall.EAGAIN
	}
	result := err
	for _, line := range lines {
		if line.Message == "" {
			continue
		}
		result = fmt.Errorf("%w: %s", result, line.Message)
		if node, ok := b.nodes[line.Context]; ok {
			return nodeError(node, result)
		}
	}
	return result
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// namedError is an error with the name of the node it's from
type namedError struct {
	node string
	error
}

func (e *namedError) Error() string { return e.node + ": " + e.error.Error() }
func (e *namedError) Unwrap() error { return e.error }

// nodeError returns an error with a node's name, unless it has one
func nodeError(node string, err error) error {
	if _, named := err.(*namedError); named {
		return err
	}
	return &namedError{node, err}
}

// avframe returns the frame of an audio or video frame, or nil
func avframe(f frame.Frame) *ff.AVFrame {
	switch f := f.(type) {
	case *frame.VideoFrame:
		return f.AVFrame
	case *frame.AudioFrame:
		return f.AVFrame
	}
	return nil
}
