package graph

import (
	"errors"
	"fmt"
	"strconv"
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

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// isGenerator returns whether a node is a filter with no inputs
func (n *Node) isGenerator() bool {
	return n.node.Type == schema.NodeFilter && len(n.inputs) == 0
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
	// as one which has transparency, so find which it is in the whole graph
	whole := newBuild(s, 1, true, v)
	if whole == nil {
		return
	}
	defer whole.close()
	defer whole.release()
	for _, n := range nodes {
		b.try(v, n.node.Name, func() error {
			return b.addGenerator(n, whole.filters[n.node.Name], threads)
		})
	}
}

// addGenerator builds a filter with no inputs, whose outputs have the formats
// which they have in the whole graph
func (b *build) addGenerator(n *Node, whole *ff.AVFilterContext, threads int) error {
	g := &generator{graph: ff.AVFilterGraph_alloc(), sinks: make(map[schema.Pad]*ff.AVFilterContext)}
	if g.graph == nil {
		return fmt.Errorf("unable to allocate a filter graph")
	}
	b.generators[n.node.Name] = g
	if err := ff.AVUtil_opt_set(unsafe.Pointer(g.graph), "threads", strconv.Itoa(threads), 0); err != nil {
		return err
	} else if err := b.addFilter(g.graph, n, false); err != nil {
		return err
	}
	for _, pad := range n.outputs {
		index, _ := pad.Pad.Index()
		sink, err := b.alloc(g.graph, n.node.Name, prefix(pad.Type)+"buffersink", pad.Pad.String())
		if err != nil {
			return err
		}
		g.sinks[pad.Pad] = sink
		if err := limitTo(sink, whole.OutputLink(uint(index))); err != nil {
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
	} else {
		params.SetSampleFormat(link.SampleFormat())
		params.SetSampleRate(link.SampleRate())
		if err := params.SetChannelLayout(link.ChannelLayout()); err != nil {
			return nil, err
		}
	}
	return b.buffer(n, pad, params)
}

// newGenerated returns a source for one of the outputs of a filter with no
// inputs. Its frames are made as they're taken, and keep their timestamps.
func newGenerated(b *build, n *Node, pad Pad) *source {
	index, _ := pad.Pad.Index()
	ctx, sink := b.sources[pad.Pad], b.generators[n.node.Name].sinks[pad.Pad]
	p := &sourcePad{pad: pad.Pad, ctx: ctx, timebase: ctx.OutputLink(0).TimeBase()}
	if pad.Type == schema.MediaVideo {
		p.rate = ff.AVBufferSink_get_frame_rate(sink)
	}
	return &source{
		node:  n,
		pads:  map[int]*sourcePad{index: p},
		clock: new(clock),
		stop:  func() {},
		generate: func() (frame.Frame, error) {
			f, err := b.frame(sink, index, 0)
			if err != nil {
				return nil, err
			}
			return f, nil
		},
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

// limitTo sets the format which a buffer sink takes to a link's, before it's
// initialized
func limitTo(sink *ff.AVFilterContext, link *ff.AVFilterLink) error {
	obj, search := unsafe.Pointer(sink), ff.AV_OPT_SEARCH_CHILDREN
	if link.Type() == ff.AVMEDIA_TYPE_AUDIO {
		return errors.Join(
			ff.AVUtil_opt_set_array_sample_fmt(obj, "sample_formats", []ff.AVSampleFormat{link.SampleFormat()}, search),
			ff.AVUtil_opt_set_array_int(obj, "samplerates", []int{link.SampleRate()}, search),
			ff.AVUtil_opt_set_array_channel_layout(obj, "channel_layouts", []ff.AVChannelLayout{link.ChannelLayout()}, search),
		)
	}
	if err := ff.AVUtil_opt_set_array_pixel_fmt(obj, "pixel_formats", []ff.AVPixelFormat{link.PixelFormat()}, search); err != nil {
		return err
	}
	if space := link.ColorSpace(); space != ff.AVCOL_SPC_UNSPECIFIED {
		if err := ff.AVUtil_opt_set_array_int(obj, "colorspaces", []int{int(space)}, search); err != nil {
			return err
		}
	}
	if r := link.ColorRange(); r != ff.AVCOL_RANGE_UNSPECIFIED {
		return ff.AVUtil_opt_set_array_int(obj, "colorranges", []int{int(r)}, search)
	}
	return nil
}
