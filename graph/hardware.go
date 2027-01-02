package graph

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// place is where a video pad's frames are
type place int

const (
	inMemory  place = iota
	onDevice        // The graph's
	anyPlace        // Of an input, which takes either
	elsewhere       // It isn't known, as for "hwmap", so nothing is added
)

// hints is what one build of a graph finds out for the next
type hints struct {
	choices   map[schema.Pad]*choice          // Which encoders are left, for a target's pad
	downloads map[schema.Pad]ff.AVPixelFormat // The format in memory of an output's frames on the device
	memory    map[schema.Pad]bool             // Targets' pads whose encoder doesn't take the format which is on the device
	sources   map[schema.Pad]bool             // Whether each source's pad decodes on the device
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// deviceFilters are what the names of filters end with, whose frames are on a type of
// device
var deviceFilters = map[string]hardware.Type{
	"_cuda": hardware.CUDA, "_npp": hardware.CUDA, "_vaapi": hardware.VAAPI, "_qsv": hardware.QSV,
	"_vt": hardware.VideoToolbox, "_videotoolbox": hardware.VideoToolbox, "_vulkan": hardware.Vulkan,
	"_opencl": hardware.Type(ff.AV_HWDEVICE_TYPE_OPENCL), "_d3d11": hardware.D3D11VA, "_d3d12": hardware.D3D12VA,
}

// placelessFilters are those which only change when frames are, or what's said of them, or
// choose some of them, so they can be on a device. FFmpeg doesn't say, and some others
// crash with these. Those which keep many, such as "reverse", aren't here, as a device may
// not have enough.
var placelessFilters = []string{
	"cue", "dejudder", "fps", "framestep", "latency", "metadata", "null", "realtime", "segment", "select", "sendcmd",
	"setdar", "setfield", "setparams", "setpts", "setsar", "settb", "split", "trim",
}

// uploadFormats are the formats which frames in memory are converted to for a device, of
// those which it has
var uploadFormats = []ff.AVPixelFormat{ff.AV_PIX_FMT_NV12, ff.AV_PIX_FMT_P010LE, ff.AV_PIX_FMT_BGRA}

// sameSamples are formats in memory, and those which devices have for them
var sameSamples = map[ff.AVPixelFormat]ff.AVPixelFormat{
	ff.AV_PIX_FMT_YUV420P:     ff.AV_PIX_FMT_NV12,
	ff.AV_PIX_FMT_YUVJ420P:    ff.AV_PIX_FMT_NV12,
	ff.AV_PIX_FMT_YUV420P10LE: ff.AV_PIX_FMT_P010LE,
}

// extraFrames and extraLive are how many of a source's frames a graph may keep, for a
// decoder whose device has a fixed number
const (
	extraFrames = maxFrames + 16
	extraLive   = 64
)

////////////////////////////////////////////////////////////////////////////////
// OPTIONS

// WithHardware sets the device which the graph uses, such as hardware.Default returns.
// The caller closes it, after the graph.
//
// Its filters can then be ones for that type of device, such as "scale_vaapi". Video is
// decoded on the device when what it's linked to takes its frames there, and encoded there
// by encoders which can. Frames are copied to the device, or from it, where they need to
// be: Validate has where each link's are.
func WithHardware(device *hardware.Device) Opt {
	return func(g *Graph) { g.device = device }
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func newHints() *hints {
	return &hints{
		choices:   make(map[schema.Pad]*choice),
		downloads: make(map[schema.Pad]ff.AVPixelFormat),
		memory:    make(map[schema.Pad]bool),
		sources:   make(map[schema.Pad]bool),
	}
}

// reset removes where frames are, before a graph is built again, as that depends on the
// encoders
func (h *hints) reset() {
	clear(h.sources)
	clear(h.downloads)
}

// deviceType returns the type of device which a filter's frames are on, or false
func deviceType(filter string) (hardware.Type, bool) {
	if filter == "hwupload_cuda" {
		return hardware.CUDA, false
	}
	if i := strings.LastIndex(filter, "_"); i >= 0 {
		t, exists := deviceFilters[filter[i:]]
		return t, exists
	}
	return 0, false
}

// checkDevice returns an error when a filter needs a device which the graph doesn't have
func (s *state) checkDevice(n *Node) error {
	t, exists := deviceType(n.node.Filter)
	if !exists || (s.device != nil && s.device.Type() == t) {
		return nil
	}

	// The frames may have a device of their own
	if slices.ContainsFunc(s.list(), func(n *Node) bool {
		return slices.Contains([]string{"hwmap", "hwupload_cuda", "libplacebo"}, n.node.Filter)
	}) {
		return nil
	}
	if s.device != nil {
		return fmt.Errorf("%s is for %v, and the graph's device is %v", n.node.Filter, t, s.device.Type())
	}
	return fmt.Errorf("%s needs a %v device: make the graph with WithHardware", n.node.Filter, t)
}

// isOther returns whether a filter's frames are on another type of device than the
// graph's, which "hwmap" maps them to
func (s *state) isOther(filter string) bool {
	t, exists := deviceType(filter)
	return exists && s.device != nil && s.device.Type() != t
}

// isPlaceless returns whether a filter takes its frames where they are
func isPlaceless(node *schema.Node) bool {
	if !slices.Contains(placelessFilters, node.Filter) {
		return false
	} else if node.Filter != "select" {
		return true
	}

	// It compares the pictures, in memory, when its expression has the "scene" variable
	opts, err := ResolveOptions(*node)
	return err == nil && !slices.ContainsFunc(opts, func(opt schema.Option) bool { return strings.Contains(opt.Value, "scene") })
}

// mapsTo returns the type of device which "hwmap" derives from that of its frames, or
// empty
func mapsTo(node *schema.Node) string {
	opts, _ := ResolveOptions(*node)
	for _, opt := range opts {
		if opt.Name == "derive_device" {
			return opt.Value
		}
	}
	return ""
}

// setDevice gives a filter the graph's device, before it's initialized
func (s *state) setDevice(ctx *ff.AVFilterContext, filter string) error {
	if s.device == nil || !ctx.Filter().Flags().Is(ff.AVFILTER_FLAG_HWDEVICE) {
		return nil
	} else if s.isOther(filter) || (filter == "libplacebo" && s.device.Type() != hardware.Vulkan) {
		return nil
	}
	ref := s.device.Context()
	if ref == nil {
		return gomedia.ErrBadParameter.With("the graph's device is closed")
	}
	defer ff.AVUtil_buffer_unref(ref)
	return ctx.SetHWDeviceContext(ref)
}

// output returns where the frames of an output pad are
func (b *build) output(s *state, pad schema.Pad) place {
	n := s.nodes[pad.Node]
	if n.node.Type == schema.NodeSource {
		if b.decodesOnDevice(s, n, pad) {
			return onDevice
		}
		return inMemory
	}
	switch filter := n.node.Filter; {
	case filter == "hwupload" || filter == "hwupload_cuda":
		return onDevice
	case filter == "hwmap":
		if s.device != nil && mapsTo(n.node) == s.device.Type().String() {
			return onDevice // Back from another type
		}
		return elsewhere
	case s.isOther(filter):
		return elsewhere
	case isPlaceless(n.node):
		// They're where its input's are
		for _, link := range s.schema.Links {
			if link.To.Node == pad.Node {
				return b.output(s, link.From)
			}
		}
	default:
		if _, exists := deviceType(filter); exists {
			return onDevice
		}
	}
	return inMemory
}

// input returns where the frames of an input pad need to be
func (b *build) input(s *state, pad schema.Pad) place {
	n := s.nodes[pad.Node]
	if n.node.Type == schema.NodeTarget {
		if e := b.targets[pad]; e != nil && e.device != nil && !b.hints.memory[pad] {
			return anyPlace
		}
		return inMemory
	}
	switch filter := n.node.Filter; {
	case filter == "hwdownload":
		return onDevice
	case filter == "hwmap":
		if to := mapsTo(n.node); s.device != nil && to != "" && to != s.device.Type().String() {
			return onDevice // To another type
		}
		return elsewhere
	case s.isOther(filter):
		return elsewhere
	case isPlaceless(n.node):
		return anyPlace
	default:
		if _, exists := deviceType(filter); exists {
			return onDevice
		}
	}
	return inMemory
}

// decodesOnDevice returns whether a source's pad has frames on the device, which is when
// it can decode the stream, and everything which they go to takes them there. The pad then
// has a pool for them.
func (b *build) decodesOnDevice(s *state, n *Node, pad schema.Pad) bool {
	if on, exists := b.hints.sources[pad]; exists && (!on || b.pools[pad] != nil) {
		return on
	}
	on := b.pool(s, n, pad)
	b.hints.sources[pad] = on
	return on
}

func (b *build) pool(s *state, n *Node, pad schema.Pad) bool {
	index, _ := pad.Index()
	stream := n.reader.Streams()[index]
	if s.device == nil || stream == nil || stream.Par().CodecType() != ff.AVMEDIA_TYPE_VIDEO {
		return false
	}
	if on, exists := b.hints.sources[pad]; !on {
		if exists || !b.takesDevice(s, pad) {
			return false
		} else if !n.stored && len(uprightFilters(n.reader.Mirrored(index), n.reader.Rotation(index))) > 0 {
			return false
		}
	}
	par := stream.Par()
	format, exists := sameSamples[par.PixelFormat()]
	if codec, _ := s.device.Decoder(par.CodecID()); codec == nil || !exists {
		return false
	}
	pool, err := s.device.FramesContext(format, par.Width(), par.Height(), 0, hardware.WithColorRange(par.ColorRange()))
	if err != nil {
		return false
	}
	b.pools[pad] = pool
	return true
}

// takesDevice returns whether everything which an output pad's frames go to takes them on
// the device
func (b *build) takesDevice(s *state, pad schema.Pad) bool {
	found := false
	for _, link := range s.schema.Links {
		if link.From != pad {
			continue
		}
		found = true
		switch b.input(s, link.To) {
		case onDevice:
			continue
		case anyPlace:
			n := s.nodes[link.To.Node]
			if n.node.Type == schema.NodeTarget {
				continue
			}
			for _, output := range n.outputs {
				if !b.takesDevice(s, output.Pad) {
					return false
				}
			}
			if len(n.outputs) == 0 {
				return false
			}
		default:
			return false
		}
	}
	return found
}

// copies returns the filters which a link needs, to copy its frames to the device, or from
// it, with their options
func (b *build) copies(s *state, link schema.Link, v *schema.Validation) []schema.Option {
	if s.device == nil || b.media(s, link) != schema.MediaVideo {
		return nil
	}
	from, to := b.output(s, link.From), b.input(s, link.To)
	switch {
	case from == inMemory && to == onDevice:
		var names []string
		has := s.device.Formats()
		for _, format := range uploadFormats {
			if slices.Contains(has, format) {
				names = append(names, format.String())
			}
		}
		if len(names) == 0 {
			return []schema.Option{schema.Opt("hwupload", "")}
		}
		return []schema.Option{schema.Opt("format", strings.Join(names, "|")), schema.Opt("hwupload", "")}
	case from == onDevice && to == inMemory:
		// FFmpeg only finds which format it has to be once it's too late to choose it
		format, exists := b.hints.downloads[link.From]
		if !exists {
			if format = b.downloadFormat(s, link.From, v); format == ff.AV_PIX_FMT_NONE {
				return nil
			}
			b.hints.downloads[link.From] = format
		}
		return []schema.Option{schema.Opt("hwdownload", ""), schema.Opt("format", format.String())}
	}
	return nil
}

func (b *build) media(s *state, link schema.Link) schema.MediaType {
	if pad, err := s.nodes[link.From.Node].output(link.From); err == nil {
		return pad.Type
	}
	return ""
}

// downloadFormat returns the format which an output's frames have in memory, by building
// the part of the graph which they come from
func (b *build) downloadFormat(s *state, pad schema.Pad, v *schema.Validation) ff.AVPixelFormat {
	part := newBuild(s.before(pad.Node), 1, true, b.hints, v)
	if part == nil {
		return ff.AV_PIX_FMT_NONE
	}
	defer part.close()
	index, _ := pad.Index()
	format := softwareFormat(part.filters[pad.Node].OutputLink(uint(index)))
	if format == ff.AV_PIX_FMT_NONE {
		v.Add(pad.Node, fmt.Sprintf("the format of output %s isn't known: add the filters hwdownload and format", pad.Pad))
	}
	return format
}

// before returns the part of a graph which a node's frames come from, with the node
func (s *state) before(name string) *state {
	part := &state{schema: &schema.Graph{}, nodes: make(map[string]*Node), device: s.device, part: true}
	var add func(string)
	add = func(name string) {
		if part.nodes[name] != nil {
			return
		}
		part.nodes[name] = s.nodes[name]
		for _, link := range s.schema.Links {
			if link.To.Node == name {
				add(link.From.Node)
				part.schema.Links = append(part.schema.Links, link)
			}
		}
	}
	add(name)
	for _, node := range s.schema.Nodes {
		if part.nodes[node.Name] != nil {
			part.schema.Nodes = append(part.schema.Nodes, node)
		}
	}
	return part
}

// endOutputs adds a buffer sink to each output of a part of a graph which isn't linked in
// it, as FFmpeg needs them to be
func (b *build) endOutputs(s *state) error {
	for _, n := range s.list() {
		if n.node.Type != schema.NodeFilter {
			continue
		}
		for _, pad := range n.outputs {
			index, _ := pad.Pad.Index()
			ctx := b.filters[n.node.Name]
			if ctx.OutputLink(uint(index)) != nil {
				continue
			}
			sink, err := b.alloc(b.graph, n.node.Name, prefix(pad.Type)+"buffersink", pad.Pad.String()+":end")
			if err != nil {
				return err
			} else if err := ff.AVFilterContext_init_dict(sink, nil); err != nil {
				return err
			} else if err := ff.AVFilterContext_link(ctx, uint(index), sink, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

// setHardware sets the device whose frames an encoder takes, when it's the graph's
func (e *encoding) setHardware(n *Node, pad schema.Pad, device *hardware.Device) {
	v, ok := e.profile.(*profile.VideoProfile)
	if device == nil || n.writer == nil || n.writer.Device() != device || !ok {
		return
	}
	info := device.Info()
	if !e.open {
		index, _ := pad.Index()
		if got, exists := n.writer.Hardware(index); exists && got.Type == info.Type && got.Device == info.Device {
			e.device = device
		}
		return
	}
	// Frames are converted to a color space or range which is set, in memory
	if device.Encoder(e.codec()) == ff.AV_PIX_FMT_NONE || v.ColorSpace != nil || v.ColorRange != nil {
		return
	} else if v.Chooses() && (v.Hardware != info.Type.String() || (v.Device != "" && v.Device != info.Device)) {
		return
	}
	e.device = device
}

// takes returns whether an encoder takes a format which frames on the device have
func (e *encoding) takes(format ff.AVPixelFormat) (bool, error) {
	same := func(f ff.AVPixelFormat) bool { return f == format || sameSamples[f] == format }
	v := e.profile.(*profile.VideoProfile)
	if !e.open || v.PixelFormat != nil {
		return same(e.profile.Par().PixelFormat()), nil
	}
	formats, err := e.writer.PixelFormats(v)
	return len(formats) == 0 || slices.ContainsFunc(formats, same), err
}

// isOnDevice returns whether a link's frames are on a device
func isOnDevice(link *ff.AVFilterLink) bool {
	return link.Type() == ff.AVMEDIA_TYPE_VIDEO && ff.AVUtil_pix_fmt_is_hwaccel(link.PixelFormat())
}

// softwareFormat returns the format of a link's frames, or the one which they have in
// memory when they're on a device
func softwareFormat(link *ff.AVFilterLink) ff.AVPixelFormat {
	if !isOnDevice(link) {
		return link.PixelFormat()
	}
	frames := link.HWFramesContext()
	if frames == nil {
		return ff.AV_PIX_FMT_NONE
	}
	defer ff.AVUtil_buffer_unref(frames)
	return ff.AVUtil_hwframe_ctx(frames).SoftwareFormat()
}

// settle returns a source's frame as the graph was built for, which is the same one, or
// another which the caller closes. It's on the device, when the decoder may have used
// software, or another format.
func (p *sourcePad) settle(f *frame.VideoFrame) (result *frame.VideoFrame, err error) {
	pool := ff.AVUtil_hwframe_ctx(p.pool)
	if f.IsHardware() && f.PixFmt() == pool.Format() && f.SoftwareFormat() == pool.SoftwareFormat() {
		return f, nil
	}
	if f.Width() != pool.Width() || f.Height() != pool.Height() {
		return nil, changed("size", fmt.Sprintf("%dx%d", f.Width(), f.Height()), fmt.Sprintf("%dx%d", pool.Width(), pool.Height()))
	}
	src := f
	if f.IsHardware() {
		if src, err = f.Download(); err != nil {
			return nil, err
		}
		defer src.Close()
	}
	if src.PixFmt() != pool.SoftwareFormat() {
		if p.convert == nil {
			// The resampler uses them until it's closed
			if p.par == nil {
				if p.par = ff.AVCodec_parameters_alloc(); p.par == nil {
					return nil, gomedia.ErrInternalError.With("unable to allocate codec parameters")
				}
			}
			p.par.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
			p.par.SetPixelFormat(pool.SoftwareFormat())
			p.par.SetWidth(pool.Width())
			p.par.SetHeight(pool.Height())
			p.par.SetColorRange(src.ColorRange())
			p.par.SetColorSpace(src.Colorspace())
			if p.convert, err = writer.NewResampler(p.par, 0, p.timebase); err != nil {
				return nil, err
			}
		}
		err := p.convert.Process(src, func(got frame.Frame) error {
			// It has timestamps of its own
			if err := ff.AVUtil_frame_copy_props(got.(*frame.VideoFrame).AVFrame, f.AVFrame); err != nil {
				return err
			}
			result, err = got.(*frame.VideoFrame).UploadTo(p.pool)
			return err
		})
		if err == nil && result == nil {
			err = gomedia.ErrInternalError.With("a frame wasn't converted")
		}
		return result, err
	}
	return src.UploadTo(p.pool)
}

// close frees what settle uses
func (p *sourcePad) close() error {
	var err error
	if p.convert != nil {
		err = p.convert.Close()
		p.convert = nil
	}
	if p.par != nil {
		ff.AVCodec_parameters_free(p.par)
		p.par = nil
	}
	return err
}

// inEncoder returns a frame which a target's encoder takes, and a function to close it
func (s *sink) inEncoder(f *frame.VideoFrame) (*frame.VideoFrame, func() error, error) {
	if !f.IsHardware() || s.node.writer.Accepts(s.index, f) {
		return f, func() error { return nil }, nil
	}
	got, err := f.Download()
	if err != nil {
		return nil, nil, errors.Join(err, gomedia.ErrBadParameter.With("the encoder can't take the device's frame"))
	}
	return got, got.Close, nil
}
