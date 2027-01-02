package graph

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"syscall"
	"unsafe"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	schema "github.com/mutablelogic/go-media/graph/schema"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// generator is a filter with no inputs, such as "testsrc2", in an FFmpeg graph
// of its own. Its frames go to a buffer source in the main one, so that FFmpeg
// returns after each frame, rather than when a target has one.
type generator struct {
	graph *ff.AVFilterGraph
	sinks map[schema.Pad]*ff.AVFilterContext
}

// sinkFormat is the format of the frames which a buffer sink takes
type sinkFormat struct {
	media  ff.AVMediaType
	pixel  ff.AVPixelFormat
	space  ff.AVColorSpace
	levels ff.AVColorRange
	sample ff.AVSampleFormat
	rate   int
	layout string
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// isGenerator returns whether a node is a filter with no inputs
func (n *Node) isGenerator() bool {
	return n.node.Type == schema.NodeFilter && len(n.inputs) == 0
}

// commandFilters send commands to the other filters in their FFmpeg graph
var commandFilters = []string{"sendcmd", "asendcmd", "zmq", "azmq"}

// sendsCommands returns whether any filter sends commands to others
func (s *state) sendsCommands() bool {
	return slices.ContainsFunc(s.list(), func(n *Node) bool {
		return slices.Contains(commandFilters, n.node.Filter)
	})
}

// addGenerators builds each filter with no inputs in a graph of its own, and
// the buffer sources for its frames
func (b *build) addGenerators(s *state, threads int, v *schema.Validation) {
	var nodes []*Node
	for _, n := range s.list() {
		if n.isGenerator() {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) == 0 {
		return
	}

	// A filter may make frames in the format which those after it need, such
	// as one which has transparency, so find which it is in the whole graph.
	// That's closed first, as a filter's input, such as a device, may only be
	// opened once at a time. It may have to be built again, as newChecked does.
	whole := newBuild(s, 1, true, b.hints, v)
	for whole != nil && whole.again {
		whole.release()
		whole.close()
		b.hints.reset()
		whole = newBuild(s, 1, true, b.hints, v)
	}
	if whole == nil {
		return
	}
	formats := make(map[schema.Pad]sinkFormat)
	for _, n := range nodes {
		for _, pad := range n.outputs {
			index, _ := pad.Pad.Index()
			b.try(v, n.node.Name, func() (err error) {
				formats[pad.Pad], err = newSinkFormat(whole.filters[n.node.Name].OutputLink(uint(index)))
				return err
			})
		}
	}
	whole.release()
	whole.close()
	if len(v.Problems) > 0 {
		return
	}
	for _, n := range nodes {
		b.try(v, n.node.Name, func() error { return b.addGenerator(s, n, formats, threads) })
	}
}

// addGenerator builds a filter with no inputs, whose outputs have the formats
// which they have in the whole graph
func (b *build) addGenerator(s *state, n *Node, formats map[schema.Pad]sinkFormat, threads int) error {
	g := &generator{graph: ff.AVFilterGraph_alloc(), sinks: make(map[schema.Pad]*ff.AVFilterContext)}
	if g.graph == nil {
		return fmt.Errorf("unable to allocate a filter graph")
	}
	b.generators[n.node.Name] = g
	if err := ff.AVUtil_opt_set(unsafe.Pointer(g.graph), "threads", strconv.Itoa(threads), 0); err != nil {
		return err
	} else if err := b.addFilter(s, g.graph, n, false); err != nil {
		return err
	}
	for _, pad := range n.outputs {
		index, _ := pad.Pad.Index()
		sink, err := b.alloc(g.graph, n.node.Name, prefix(pad.Type)+"buffersink", pad.Pad.String())
		if err != nil {
			return err
		}
		g.sinks[pad.Pad] = sink
		if err := formats[pad.Pad].limit(sink); err != nil {
			return err
		} else if err := ff.AVFilterContext_init_dict(sink, nil); err != nil {
			return err
		} else if err := ff.AVFilterContext_link(b.filters[n.node.Name], uint(index), sink, 0); err != nil {
			return err
		}
	}
	if err := ff.AVFilterGraph_config(g.graph); err != nil {
		return err
	}
	for _, pad := range n.outputs {
		ctx, err := b.generated(n, pad, g.sinks[pad.Pad])
		if err != nil {
			return err
		}
		b.sources[pad.Pad] = ctx
	}
	return nil
}

// generated returns a buffer source for the frames which a buffer sink has
func (b *build) generated(n *Node, pad Pad, sink *ff.AVFilterContext) (*ff.AVFilterContext, error) {
	params, link := ff.AVBufferSrc_parameters_alloc(), sink.InputLink(0)
	if params == nil {
		return nil, fmt.Errorf("unable to allocate parameters")
	}
	defer ff.AVBufferSrc_parameters_free(params)
	params.SetTimeBase(link.TimeBase())
	if pad.Type == schema.MediaVideo {
		params.SetPixFmt(link.PixelFormat())
		params.SetSize(link.Width(), link.Height())
		params.SetSampleAspectRatio(link.SampleAspectRatio())
		params.SetFrameRate(ff.AVBufferSink_get_frame_rate(sink))
		params.SetColorSpace(link.ColorSpace())
		params.SetColorRange(link.ColorRange())
		params.SetHWFramesContext(ff.AVBufferSink_get_hw_frames_ctx(sink))
	} else {
		params.SetSampleFormat(link.SampleFormat())
		params.SetSampleRate(link.SampleRate())
		if err := params.SetChannelLayout(link.ChannelLayout()); err != nil {
			return nil, err
		}
	}
	return b.buffer(n, pad, params)
}

// newGenerated returns a source for a filter with no inputs, whose frames keep
// their timestamps
func newGenerated(b *build, n *Node) *source {
	s := &source{
		node:      n,
		pads:      make(map[int]*sourcePad),
		clock:     new(clock),
		stop:      func() {},
		generator: b.generators[n.node.Name],
	}
	for _, pad := range n.outputs {
		index, _ := pad.Pad.Index()
		ctx := b.sources[pad.Pad]
		p := &sourcePad{pad: pad.Pad, ctx: ctx, timebase: ctx.OutputLink(0).TimeBase(), clock: s.clock}
		if pad.Type == schema.MediaVideo {
			p.rate = ff.AVBufferSink_get_frame_rate(s.generator.sinks[pad.Pad])
		}
		s.pads[index] = p
	}
	return s
}

// generate runs a filter with no inputs until it has a frame for the output
// which the graph has asked for most, and adds the frames from each of its
// outputs to the graph, so none are left to wait. An output which has ended
// isn't run, as the filter may have to read all of its input to find that
// there are no more.
func (r *run) generate(s *source) error {
	var next *sourcePad
	var most uint
	for _, pad := range s.node.outputs {
		index, _ := pad.Pad.Index()
		if p := s.pads[index]; !p.closed {
			if requests := ff.AVBufferSrc_get_nb_failed_requests(p.ctx); next == nil || requests > most {
				next, most = p, requests
			}
		}
	}
	if next == nil {
		return nil
	}
	if err := r.build.call(func() error {
		return ff.AVBufferSink_get_frame_flags(s.generator.sinks[next.pad], nil, ff.AV_BUFFERSINK_FLAG_PEEK)
	}); err != nil && !errors.Is(err, io.EOF) {
		return nodeError(s.node.node.Name, err)
	}
	for _, pad := range s.node.outputs {
		index, _ := pad.Pad.Index()
		if err := r.generatePad(s, index, s.generator.sinks[pad.Pad]); err != nil {
			return err
		}
	}
	return nil
}

// generatePad adds the frames which one of a filter's outputs has to the graph,
// and ends its pad when the output has
func (r *run) generatePad(s *source, index int, sink *ff.AVFilterContext) error {
	for {
		f, err := r.build.frame(sink, index, ff.AV_BUFFERSINK_FLAG_NO_REQUEST)
		if errors.Is(err, io.EOF) {
			return r.closePad(s.pads[index])
		} else if errors.Is(err, syscall.EAGAIN) {
			return nil
		} else if err != nil {
			return nodeError(s.node.node.Name, err)
		}
		err = r.add(s, f)
		f.Close()
		if err != nil {
			return err
		}
	}
}

// generated sets when a frame ends, which keeps its timestamp
func (p *sourcePad) generated(f *ff.AVFrame) {
	f.SetTimeBase(p.timebase)
	if f.Pts() != int64(ff.AV_NOPTS_VALUE) {
		p.next = f.Pts() + p.duration(f)
	}
}

// frame returns a frame from a buffer sink, for a stream, or io.EOF at its end
func (b *build) frame(sink *ff.AVFilterContext, stream, flags int) (frame.Frame, error) {
	var f frame.Frame
	var err error
	if ff.AVBufferSink_get_type(sink) == ff.AVMEDIA_TYPE_VIDEO {
		f, err = frame.NewVideoFrame(stream)
	} else {
		f, err = frame.NewAudioFrame(stream)
	}
	if err != nil {
		return nil, err
	}
	if err := b.call(func() error {
		return ff.AVBufferSink_get_frame_flags(sink, avframe(f), flags)
	}); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// newSinkFormat returns a link's format, which is valid once its graph is freed
func newSinkFormat(link *ff.AVFilterLink) (sinkFormat, error) {
	f := sinkFormat{media: link.Type()}
	if f.media != ff.AVMEDIA_TYPE_AUDIO {
		f.pixel, f.space, f.levels = link.PixelFormat(), link.ColorSpace(), link.ColorRange()
		return f, nil
	}
	var err error
	layout := link.ChannelLayout()
	f.sample, f.rate = link.SampleFormat(), link.SampleRate()
	f.layout, err = ff.AVUtil_channel_layout_describe(&layout)
	return f, err
}

// limit sets the format which a buffer sink takes, before it's initialized
func (f sinkFormat) limit(sink *ff.AVFilterContext) error {
	obj, search := unsafe.Pointer(sink), ff.AV_OPT_SEARCH_CHILDREN
	if f.media == ff.AVMEDIA_TYPE_AUDIO {
		var layout ff.AVChannelLayout
		if err := ff.AVUtil_channel_layout_from_string(&layout, f.layout); err != nil {
			return err
		}
		defer ff.AVUtil_channel_layout_uninit(&layout)
		return errors.Join(
			ff.AVUtil_opt_set_array_sample_fmt(obj, "sample_formats", []ff.AVSampleFormat{f.sample}, search),
			ff.AVUtil_opt_set_array_int(obj, "samplerates", []int{f.rate}, search),
			ff.AVUtil_opt_set_array_channel_layout(obj, "channel_layouts", []ff.AVChannelLayout{layout}, search),
		)
	}
	if err := ff.AVUtil_opt_set_array_pixel_fmt(obj, "pixel_formats", []ff.AVPixelFormat{f.pixel}, search); err != nil {
		return err
	}
	if f.space != ff.AVCOL_SPC_UNSPECIFIED {
		if err := ff.AVUtil_opt_set_array_int(obj, "colorspaces", []int{int(f.space)}, search); err != nil {
			return err
		}
	}
	if f.levels != ff.AVCOL_RANGE_UNSPECIFIED {
		return ff.AVUtil_opt_set_array_int(obj, "colorranges", []int{int(f.levels)}, search)
	}
	return nil
}
