package graph

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"unsafe"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// build is an FFmpeg graph of a graph's nodes: a buffer source for each
// source pad which is linked, a filter for each filter node, and a buffer
// sink for each target pad which is linked. A source pad with more than one
// link has a "split" or "asplit" after it, and one whose video is stored turned
// or mirrored has filters which undo that before it. When it's to run, a filter with no
// inputs has a graph of its own, and buffer sources in this one.
type build struct {
	graph      *ff.AVFilterGraph
	generators map[string]*generator              // Each filter node's which has no inputs
	filters    map[string]*ff.AVFilterContext     // Each filter node's
	sources    map[schema.Pad]*ff.AVFilterContext // Each source pad's
	upright    map[schema.Pad]*ff.AVFilterContext // After those whose video is turned
	sinks      map[schema.Pad]*ff.AVFilterContext // Each target pad's
	targets    map[schema.Pad]*encoding           // Each target pad's, for a writer
	pools      map[schema.Pad]*ff.AVBufferRef     // For each source pad's frames which are on the device
	hints      *hints                             // From the builds before it
	device     *hardware.Device                   // The graph's, or nil
	again      bool                               // It has to be built again, with its hints
	links      []buildLink                        // For each of the graph's
	nodes      map[unsafe.Pointer]string          // The node each context is for
}

// buildLink is where a link is in the FFmpeg graph
type buildLink struct {
	link    schema.Link
	source  *ff.AVFilterContext // What a split comes after, when there is one
	from    *ff.AVFilterContext
	fromPad uint
	to      *ff.AVFilterContext
	toPad   uint
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// fileOptions is the option of each filter which writes a file when it's
// initialized, configured or freed, rather than for its frames
var fileOptions = map[string]string{
	"ametadata":     "file",
	"curves":        "plot",
	"deshake":       "filename",
	"firequalizer":  "dumpfile",
	"libvmaf":       "log_path",
	"loudnorm":      "stats_file",
	"metadata":      "file",
	"paletteuse":    "debug_kdtree",
	"psnr":          "stats_file",
	"ssim":          "stats_file",
	"ssim360":       "stats_file",
	"vidstabdetect": "result",
	"vmafmotion":    "stats_file",
	"whisper":       "destination",
	"xpsnr":         "stats_file",
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// newChecked is newBuild, and opens the encoder of each target. When one of some which
// can be chosen doesn't take the size of the graph's frames, it's built again for the next,
// as that may have other formats. It's also built again when an encoder doesn't take the
// format which its frames have on a device.
func newChecked(s *state, threads int, check bool, v *schema.Validation) *build {
	hints := newHints()
	for {
		b := newBuild(s, threads, check, hints, v)
		if b == nil {
			return nil
		}
		if !b.again {
			b.again = b.checkEncoders(s, v)
		}
		if len(v.Problems) == 0 && !b.again {
			return b
		}
		b.release()
		b.close()
		if len(v.Problems) > 0 {
			return nil
		}

		// Where frames are depends on the encoders
		clear(hints.sources)
		clear(hints.downloads)
	}
}

// newBuild builds and configures the FFmpeg graph, with a number of threads
// for its filters. When it's only to be checked, its filters don't write files.
// The problems it has are added to the validation, and it's nil when there are
// any.
func newBuild(s *state, threads int, check bool, hints *hints, v *schema.Validation) *build {
	b := &build{
		graph:      ff.AVFilterGraph_alloc(),
		generators: make(map[string]*generator),
		filters:    make(map[string]*ff.AVFilterContext),
		sources:    make(map[schema.Pad]*ff.AVFilterContext),
		upright:    make(map[schema.Pad]*ff.AVFilterContext),
		sinks:      make(map[schema.Pad]*ff.AVFilterContext),
		targets:    make(map[schema.Pad]*encoding),
		pools:      make(map[schema.Pad]*ff.AVBufferRef),
		hints:      hints,
		device:     s.device,
		nodes:      make(map[unsafe.Pointer]string),
	}
	if b.graph == nil {
		v.Add("", "unable to allocate a filter graph")
		return nil
	}

	// Each step needs what the one before it made
	count := len(v.Problems)
	for _, fn := range []func(){
		func() {
			b.try(v, "", func() error {
				return ff.AVUtil_opt_set(unsafe.Pointer(b.graph), "threads", strconv.Itoa(threads), 0)
			})
		},
		func() {
			// A filter in another graph can't be sent commands
			if !check && !s.sendsCommands() {
				b.addGenerators(s, threads, v)
			}
		},
		func() { b.addNodes(s, check, v) },
		func() { b.addLinks(s, v) },
		func() {
			if s.part {
				b.try(v, "", func() error { return b.endOutputs(s) })
			}
		},
		func() { b.try(v, "", func() error { return ff.AVFilterGraph_config(b.graph) }) },
		func() { b.addProfiles(s, v) },
	} {
		if fn(); len(v.Problems) > count {
			b.release()
			b.close()
			return nil
		}
	}
	return b
}

// release frees the targets' profiles, when no writer is opened with them
func (b *build) release() {
	for _, e := range b.targets {
		e.release()
	}
}

func (b *build) close() {
	quiet(func() {
		ff.AVFilterGraph_free(b.graph)
		for _, g := range b.generators {
			ff.AVFilterGraph_free(g.graph)
		}
	})
	for _, pool := range b.pools {
		ff.AVUtil_buffer_unref(pool)
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// try calls a function, and when it returns an error, adds a problem for each
// error which FFmpeg logged, with the node whose filter logged it, or for the
// error itself when it logged none
func (b *build) try(v *schema.Validation, node string, fn func() error) {
	var err error
	lines := quiet(func() { err = fn() })
	if err == nil {
		return
	}
	for _, line := range lines {
		name := node
		if n, ok := b.nodes[line.Context]; ok {
			name = n
		}
		v.Add(name, line.Message)
	}
	if len(lines) == 0 {
		v.Add(node, err.Error())
	}
}

// alloc allocates a filter for a node in a graph, without initializing it
func (b *build) alloc(graph *ff.AVFilterGraph, node, filter, name string) (*ff.AVFilterContext, error) {
	f, err := getFilter(filter)
	if err != nil {
		return nil, err
	}
	ctx := ff.AVFilterGraph_alloc_filter(graph, f, name)
	if ctx == nil {
		return nil, fmt.Errorf("unable to allocate filter %q", filter)
	}

	b.addContext(node, unsafe.Pointer(ctx))
	return ctx, nil
}

// addContext adds the node which a filter's context, and those of what it
// has, are for, as FFmpeg logs with any of them
func (b *build) addContext(node string, obj unsafe.Pointer) {
	b.nodes[obj] = node
	for child := ff.AVUtil_opt_child_next(obj, nil); child != nil; child = ff.AVUtil_opt_child_next(obj, child) {
		b.addContext(node, child)
	}
}

// addFilter adds a filter node to a graph. When it's only to be checked, it
// doesn't write files.
func (b *build) addFilter(s *state, graph *ff.AVFilterGraph, n *Node, check bool) error {
	if err := s.checkDevice(n); err != nil {
		return err
	}
	ctx, err := b.alloc(graph, n.node.Name, n.node.Filter, n.node.Name)
	if err != nil {
		return err
	}
	opts, err := ResolveOptions(*n.node)
	if err != nil {
		return err
	}
	if check {
		if opts, err = withoutFiles(n.node.Filter, opts); err != nil {
			return err
		}
	}
	for _, opt := range opts {
		if err := ff.AVUtil_opt_set(unsafe.Pointer(ctx), opt.Name, opt.Value, ff.AV_OPT_SEARCH_CHILDREN); err != nil {
			return err
		}
	}
	b.filters[n.node.Name] = ctx
	if err := s.setDevice(ctx, n.node.Filter); err != nil {
		return err
	}
	if err := ff.AVFilterContext_init_dict(ctx, nil); err != nil {
		return err
	}
	b.addContext(n.node.Name, unsafe.Pointer(ctx))
	return nil
}

func (b *build) addNodes(s *state, check bool, v *schema.Validation) {
	// Filters
	for _, n := range s.list() {
		if n.node.Type != schema.NodeFilter || b.generators[n.node.Name] != nil {
			continue
		}
		b.try(v, n.node.Name, func() error { return b.addFilter(s, b.graph, n, check) })
	}

	// The encoders of targets, as where frames are depends on them
	for _, link := range s.schema.Links {
		to := s.nodes[link.To.Node]
		if to.node.Type != schema.NodeTarget {
			continue
		}
		b.try(v, link.To.Node, func() error {
			pad, err := s.nodes[link.From.Node].output(link.From)
			if err != nil {
				return nil // It's reported below
			}
			e, err := to.encoding(link.To, pad.Type, b.hints.choices[link.To])
			if err != nil || e == nil {
				return err
			}
			e.setHardware(to, link.To, s.device)
			b.targets[link.To] = e
			return nil
		})
	}

	// Buffer sources and sinks, for each pad which is linked
	tried := make(map[schema.Pad]bool)
	for _, link := range s.schema.Links {
		pad, err := s.nodes[link.From.Node].output(link.From)
		if err != nil {
			v.Add(link.From.Node, err.Error())
			continue
		}
		if from := s.nodes[link.From.Node]; from.node.Type == schema.NodeSource && !tried[link.From] {
			tried[link.From] = true
			b.try(v, link.From.Node, func() error {
				ctx, err := b.source(s, from, pad)
				b.sources[link.From] = ctx
				if err != nil {
					return err
				}
				return b.addUpright(from, pad, ctx)
			})
		}
		if to := s.nodes[link.To.Node]; to.node.Type == schema.NodeTarget {
			b.try(v, link.To.Node, func() error {
				ctx, err := b.alloc(b.graph, link.To.Node, prefix(pad.Type)+"buffersink", link.To.String())
				if err != nil {
					return err
				}
				b.sinks[link.To] = ctx
				if e := b.targets[link.To]; e != nil {
					if b.output(s, link.From) != onDevice || b.input(s, link.To) == inMemory {
						e.device = nil
					}
					if err := e.limit(ctx); err != nil {
						return err
					}
				}
				return ff.AVFilterContext_init_dict(ctx, nil)
			})
		}
	}
}

// source returns a buffer source for a source's pad, in the format which its
// stream decodes to
func (b *build) source(s *state, n *Node, pad Pad) (*ff.AVFilterContext, error) {
	index, _ := pad.Pad.Index()
	stream := n.reader.Streams()[index]
	if stream == nil {
		return nil, fmt.Errorf("stream %d isn't there, or the reader is closed", index)
	}
	par, timebase := stream.Par(), stream.TimeBase()
	if err := n.reader.CheckDecoder(index); err != nil {
		return nil, fmt.Errorf("stream %d can't be decoded: %w", index, err)
	}

	if timebase == nil {
		return nil, fmt.Errorf("stream %d has no timebase", index)
	}

	params := ff.AVBufferSrc_parameters_alloc()
	if params == nil {
		return nil, fmt.Errorf("unable to allocate parameters")
	}
	defer ff.AVBufferSrc_parameters_free(params)
	params.SetTimeBase(*timebase)
	if pad.Type == schema.MediaVideo {
		if par.PixelFormat() == ff.AV_PIX_FMT_NONE {
			return nil, fmt.Errorf("stream %d has no pixel format", index)
		}
		params.SetPixFmt(par.PixelFormat())
		params.SetSize(par.Width(), par.Height())
		params.SetSampleAspectRatio(n.reader.SampleAspectRatio(index))
		params.SetFrameRate(n.reader.FrameRate(index))
		params.SetColorSpace(par.ColorSpace())
		params.SetColorRange(par.ColorRange())
		if b.decodesOnDevice(s, n, pad.Pad) {
			pool := b.pools[pad.Pad]
			params.SetPixFmt(ff.AVUtil_hwframe_ctx(pool).Format())
			params.SetHWFramesContext(pool)
		}
	} else {
		if par.SampleFormat() == ff.AV_SAMPLE_FMT_NONE {
			return nil, fmt.Errorf("stream %d has no sample format", index)
		}
		// Timestamps count samples, which a container's may not be exact to
		params.SetTimeBase(ff.AVUtil_rational(1, par.SampleRate()))
		params.SetSampleFormat(par.SampleFormat())
		params.SetSampleRate(par.SampleRate())

		// A stream may only have a number of channels, as with WAV files
		layout := par.ChannelLayout()
		if layout.Order() == ff.AV_CHANNEL_ORDER_UNSPEC {
			ff.AVUtil_channel_layout_default(&layout, layout.NumChannels())
		}
		if err := params.SetChannelLayout(layout); err != nil {
			return nil, err
		}
	}

	return b.buffer(n, pad, params)
}

// buffer returns a buffer source for a node's pad, with a format
func (b *build) buffer(n *Node, pad Pad, params *ff.AVBufferSrcParameters) (*ff.AVFilterContext, error) {
	ctx, err := b.alloc(b.graph, n.node.Name, prefix(pad.Type)+"buffer", pad.Pad.String())
	if err != nil {
		return nil, err
	}
	if err := ff.AVBufferSrc_parameters_set(ctx, params); err != nil {
		return nil, err
	}
	return ctx, ff.AVFilterContext_init_dict(ctx, nil)
}

func (b *build) addLinks(s *state, v *schema.Validation) {
	// How many links each source pad has
	count := make(map[schema.Pad]uint)
	for _, link := range s.schema.Links {
		if b.sources[link.From] != nil {
			count[link.From]++
		}
	}

	next := make(map[schema.Pad]uint)
	splits := make(map[schema.Pad]*ff.AVFilterContext)
	for _, link := range s.schema.Links {
		l := buildLink{link: link}
		b.try(v, link.From.Node, func() error {
			// From a filter, a buffer source, or its split
			ctx := b.sources[link.From]
			if upright := b.upright[link.From]; upright != nil {
				ctx = upright
			}
			if ctx == nil {
				index, _ := link.From.Index()
				l.from, l.fromPad = b.filters[link.From.Node], uint(index)
			} else if count[link.From] == 1 {
				l.from = ctx
			} else {
				if splits[link.From] == nil {
					split, err := b.split(s, link.From, ctx, count[link.From])
					if err != nil {
						return err
					}
					splits[link.From] = split
				}
				l.source, l.from, l.fromPad = ctx, splits[link.From], next[link.From]
				next[link.From]++
			}

			// To a filter, or a buffer sink
			if ctx := b.sinks[link.To]; ctx == nil {
				index, _ := link.To.Index()
				l.to, l.toPad = b.filters[link.To.Node], uint(index)
			} else {
				l.to = ctx
			}
			b.links = append(b.links, l)

			// Through filters which copy its frames to the device, or from it
			before, beforePad := l.from, l.fromPad
			for i, filter := range b.copies(s, link, v) {
				ctx, err := b.alloc(b.graph, link.To.Node, filter.Name, fmt.Sprintf("%v:%s:%d", link.To, filter.Name, i))
				if err != nil {
					return err
				} else if err := s.setDevice(ctx, filter.Name); err != nil {
					return err
				} else if err := ff.AVFilterContext_init_str(ctx, filter.Value); err != nil {
					return err
				} else if err := ff.AVFilterContext_link(before, beforePad, ctx, 0); err != nil {
					return err
				}
				before, beforePad = ctx, 0
			}
			return ff.AVFilterContext_link(before, beforePad, l.to, l.toPad)
		})
	}
}

// split returns a filter which copies a source's frames to a number of outputs
func (b *build) split(s *state, pad schema.Pad, source *ff.AVFilterContext, outputs uint) (*ff.AVFilterContext, error) {
	p, err := s.nodes[pad.Node].output(pad)
	if err != nil {
		return nil, err
	}
	ctx, err := b.alloc(b.graph, pad.Node, prefix(p.Type)+"split", pad.String()+":split")
	if err != nil {
		return nil, err
	}
	if err := ff.AVUtil_opt_set_int(unsafe.Pointer(ctx), "outputs", int64(outputs), ff.AV_OPT_SEARCH_CHILDREN); err != nil {
		return nil, err
	} else if err := ff.AVFilterContext_init_dict(ctx, nil); err != nil {
		return nil, err
	}
	return ctx, ff.AVFilterContext_link(source, 0, ctx, 0)
}

// addProfiles completes the profile of each target's pad with what the graph
// produces, now it's configured, and adds how they don't match
func (b *build) addProfiles(s *state, v *schema.Validation) {
	b.eachTarget(s, func(pad schema.Pad, e *encoding) {
		add := func(err error) {
			v.Add(pad.Node, fmt.Sprintf("%s input %s: %v", e.media, pad.Pad, err))
		}
		if e.device != nil {
			if takes, err := e.takes(softwareFormat(b.sinks[pad].InputLink(0))); err != nil {
				add(err)
				return
			} else if !takes {
				b.hints.memory[pad], b.again = true, true
				return
			}
		}
		if err := e.complete(b.sinks[pad]); err != nil {
			add(err)
			return
		}
		if p, ok := e.profile.(*profile.VideoProfile); ok && e.open {
			if err := s.completeColor(pad, p, b.sinks[pad]); err != nil {
				add(err)
				return
			}
		}
		for _, err := range e.check(b.sinks[pad]) {
			add(err)
		}
	})
}

// checkEncoders adds the profiles which their encoder doesn't take, or returns true when
// there are others to build the graph again for
func (b *build) checkEncoders(s *state, v *schema.Validation) (again bool) {
	b.eachTarget(s, func(pad schema.Pad, e *encoding) {
		err := tried(e.tryOpen)
		if err == nil {
			return
		}
		err = fmt.Errorf("%s: %w", e.codec().Name(), err)
		if len(e.others) > 0 && !errors.Is(err, gomedia.ErrBadParameter) {
			b.hints.choices[pad] = &choice{others: e.others, failed: append(slices.Clone(e.failed), err)}
			again = true
			return
		}
		v.Add(pad.Node, fmt.Sprintf("%s input %s: %v", e.media, pad.Pad, errors.Join(append(slices.Clone(e.failed), err)...)))
	})
	return again
}

// eachTarget calls a function with the profile of each target's pad, in the
// order they're linked
func (b *build) eachTarget(s *state, fn func(schema.Pad, *encoding)) {
	for _, link := range s.schema.Links {
		if e := b.targets[link.To]; e != nil {
			fn(link.To, e)
		}
	}
}

// formats returns the format of each link
func (b *build) formats() []schema.LinkFormat {
	result := make([]schema.LinkFormat, 0, len(b.links))
	for _, l := range b.links {
		from, to := l.from.OutputLink(l.fromPad), l.to.InputLink(l.toPad)
		f := schema.LinkFormat{Link: l.link, Format: newFormat(from)}
		converted := from != to
		if l.source != nil {
			before := l.source.OutputLink(0)
			f.Format = newFormat(before)
			converted = converted || before != l.from.InputLink(0)
		}
		if converted {
			// FFmpeg added a filter between them, to convert the frames
			converted := newFormat(to)
			f.Converted = &converted
		}
		if sink := b.sinks[l.link.To]; sink != nil && f.Format.Type == schema.MediaVideo {
			f.Format.FrameRate = rational(ff.AVBufferSink_get_frame_rate(sink))
			if f.Converted != nil {
				f.Converted.FrameRate = f.Format.FrameRate
			}
		}
		result = append(result, f)
	}
	return result
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// prefix returns what the name of a filter for audio starts with
func prefix(media schema.MediaType) string {
	if media == schema.MediaAudio {
		return "a"
	}
	return ""
}

func newFormat(link *ff.AVFilterLink) schema.Format {
	f := schema.Format{Type: schema.MediaVideo, TimeBase: rational(link.TimeBase())}
	if link.Type() == ff.AVMEDIA_TYPE_AUDIO {
		f.Type = schema.MediaAudio
		f.SampleRate = link.SampleRate()
		f.SampleFormat = ff.AVUtil_get_sample_fmt_name(link.SampleFormat())
		layout := link.ChannelLayout()
		f.ChannelLayout, _ = ff.AVUtil_channel_layout_describe(&layout)
		return f
	}
	f.Width, f.Height = link.Width(), link.Height()
	f.PixelFormat = ff.AVUtil_get_pix_fmt_name(link.PixelFormat())
	if frames := link.HWFramesContext(); frames != nil {
		f.PixelFormat = ff.AVUtil_get_pix_fmt_name(softwareFormat(link))
		f.Hardware = hardware.Type(ff.AVUtil_hwdevice_ctx(ff.AVUtil_hwframe_ctx(frames).Device()).Type()).String()
		ff.AVUtil_buffer_unref(frames)
	}
	f.SampleAspectRatio = rational(link.SampleAspectRatio())
	if space := link.ColorSpace(); space != ff.AVCOL_SPC_UNSPECIFIED {
		f.ColorSpace = ff.AVUtil_color_space_name(space)
	}
	if r := link.ColorRange(); r != ff.AVCOL_RANGE_UNSPECIFIED {
		f.ColorRange = ff.AVUtil_color_range_name(r)
	}
	return f
}

// rational returns a number as "num/den", or empty when it isn't known
func rational(r ff.AVRational) string {
	if r.Num() == 0 || r.Den() == 0 {
		return ""
	}
	return fmt.Sprintf("%d/%d", r.Num(), r.Den())
}

// protocol matches a URL, rather than a path, which may start with a drive
var protocol = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]+:`)

// withoutFiles returns a filter's options, which have the filter's names, with
// the null device in place of a file which it would write, and an error when
// it couldn't write it
func withoutFiles(filter string, opts []schema.Option) ([]schema.Option, error) {
	name, exists := fileOptions[filter]
	if !exists {
		return opts, nil
	}
	found := false
	for i, opt := range opts {
		if opt.Name != name || opt.Value == "" {
			continue
		} else if err := checkFile(opt.Value); err != nil {
			return nil, fmt.Errorf("option %q: %w", name, err)
		}
		opts[i].Value, found = os.DevNull, true
	}

	// It has a file when it isn't given one
	if filter == "vidstabdetect" && !found {
		opts = append(opts, schema.Opt(name, os.DevNull))
	}
	return opts, nil
}

// writesFiles returns whether any filter is one which writes a file
func (s *state) writesFiles() bool {
	return slices.ContainsFunc(s.list(), func(n *Node) bool {
		_, exists := fileOptions[n.node.Filter]
		return exists
	})
}

// checkFile returns an error when a file can't be written, without changing
// it, or making it. A URL, or "-" for the standard output, isn't checked.
func checkFile(path string) error {
	if path == "-" || protocol.MatchString(path) {
		return nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		dir := filepath.Dir(path)
		if info, err := os.Stat(dir); err != nil {
			return err
		} else if !info.IsDir() {
			return fmt.Errorf("%s isn't a directory", dir)
		}
		return nil
	} else if err != nil {
		return err
	} else if info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	} else if !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	return f.Close()
}
