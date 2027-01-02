package writer

import (
	"errors"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	hdr "github.com/mutablelogic/go-media/internal/hdr"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// PacketFn is called for each packet an Encoder produces, and with nil after those
// of each call to Encode or Flush. Returning io.EOF
// stops encoding early without being treated as an error.
type PacketFn func(*ff.AVPacket) error

// subtitleBufferSize is the scratch buffer AVCodec_encode_subtitle writes
// into. Subtitles are text or small bitmaps, never anywhere near this size.
const subtitleBufferSize = 65536

// subtitleTimeBase is the default timebase (milliseconds) used for a
// subtitle codec context/packets when the profile has none of its own
// (profile.Profile.TimeBase always returns nil for subtitles - there's no
// sample rate or frame rate to derive one from). Milliseconds matches both
// AVSubtitle's own start/end display time convention and common container
// defaults (e.g. Matroska's own default subtitle stream timebase).
//
// Encoder.Encode never rescales - see its docs - so Writer.open must give
// the muxed AVStream this same timebase for a subtitle stream, or packets
// built against it here will be mis-timed once muxed.
var subtitleTimeBase = ff.AVUtil_rational(1, 1000)

// subtitleHeader is the ASS header of subtitles which are encoded, with the default
// style. It's the one which FFmpeg's decoders make for formats such as SRT.
const subtitleHeader = `[Script Info]
ScriptType: v4.00+
PlayResX: 384
PlayResY: 288
ScaledBorderAndShadow: yes
YCbCr Matrix: None

[V4+ Styles]
Format: Name, Fontname, Fontsize, PrimaryColour, SecondaryColour, OutlineColour, BackColour, Bold, Italic, Underline, StrikeOut, ScaleX, ScaleY, Spacing, Angle, BorderStyle, Outline, Shadow, Alignment, MarginL, MarginR, MarginV, Encoding
Style: Default,Arial,16,&Hffffff,&Hffffff,&H0,&H0,0,0,0,0,100,100,0,0,1,1,0,2,10,10,10,1

[Events]
Format: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text
`

// subtitleLast is how long the last subtitle is shown for, in milliseconds, when it has
// no end. Any other without one is shown until the next.
const subtitleLast = 5000

// assText and plainText escape plain text as that of an ASS event, for the ASS
// encoders and for others. Backslashes are followed by a word joiner, which isn't
// visible, as FFmpeg's own decoders do, so they aren't taken as a code. Only ASS has an
// escape for a brace, which the others would write as it is.
var (
	assText   = strings.NewReplacer("\\", "\\\u2060", "{", "\\{{}", "\r\n", "\\N", "\n", "\\N")
	plainText = strings.NewReplacer("{\\", "{\u2060\\\u2060", "\\N", "\\\u2060N", "\\n", "\\\u2060n", "\r\n", "\\N", "\n", "\\N")
)

// subtitles are those of a stream which are being encoded
type subtitles struct {
	events int              // The number of subtitles encoded
	held   []subtitlePacket // Those after one whose end isn't known yet, in order
}

type subtitlePacket struct {
	*ff.AVPacket
	open bool // It has no duration yet
}

// Encoder is a standalone, muxer-agnostic collection of codec encoders keyed
// by caller-chosen stream ID. Unlike Writer, it never creates an AVStream or
// AVFormatContext, so each codec context here has no muxer-owned AVStream to
// free it — Encoder itself owns every context it opens and must free them in
// Close().
type Encoder struct {
	sync.RWMutex
	codecs    map[int]*ff.AVCodecContext
	subtitles map[int]*subtitles
	surfaces  map[int]*surfaces // of the streams whose encoders take a device's frames
	device    *hardware.Device  // or nil for the default one for an encoder which needs it
	chosen    map[int]chosen    // of the streams whose encoder was chosen from some
	fn        PacketFn
}

//////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// NewEncoder creates an empty Encoder that passes every packet it produces
// to fn. Use Add to register a codec for each stream ID before calling
// Encode.
func NewEncoder(fn PacketFn) (*Encoder, error) {
	if fn == nil {
		return nil, gomedia.ErrBadParameter.With("nil callback function")
	}
	return &Encoder{codecs: make(map[int]*ff.AVCodecContext), subtitles: make(map[int]*subtitles), surfaces: make(map[int]*surfaces), chosen: make(map[int]chosen), fn: fn}, nil
}

// SetHardware sets the device which hardware encoders use, for the streams which are
// added after it. Frames which are on the device are encoded without being copied to
// memory, and others are copied to it. Software encoders don't use it.
//
// Without it, an encoder which only takes frames on a device, such as "h264_vaapi", uses
// the one which hardware.DefaultEncoder opens, and others, such as "h264_nvenc", take
// frames from memory. The caller closes the device, after the streams are added.
func (e *Encoder) SetHardware(device *hardware.Device) {
	e.Lock()
	defer e.Unlock()
	e.device = device
}

// Device returns the device of SetHardware, or nil
func (e *Encoder) Device() *hardware.Device {
	e.RLock()
	defer e.RUnlock()
	return e.device
}

// Add opens a codec context for streamID from the given profile. Codec-
// specific options come from profile.Options(), applied the same way
// Writer applies Output.Opts to the format context. Any flags (e.g.
// AV_CODEC_FLAG_GLOBAL_HEADER, which muxers like mp4/mov require so the
// codec emits extradata instead of repeating headers in-band) are set on
// the codec context before it is opened.
//
// When a video profile's encoder is chosen, by its codec being such as "h264" or its
// hardware option, each of its Encoders is opened until one can be: see Chosen.
func (e *Encoder) Add(streamID int, p profile.Profile, flags ...ff.AVCodecFlag) error {
	e.Lock()
	defer e.Unlock()

	if p == nil {
		return gomedia.ErrBadParameter.With("nil profile")
	}
	if v, ok := p.(*profile.VideoProfile); ok && v != nil && v.Chooses() {
		return e.addChosen(streamID, v, flags)
	}
	return e.add(streamID, p, e.device, flags)
}

// add opens the encoder of a profile, which uses the device, if any
func (e *Encoder) add(streamID int, p profile.Profile, device *hardware.Device, flags []ff.AVCodecFlag) error {
	codec := p.Codec().Context()
	if codec == nil {
		return gomedia.ErrBadParameter.With("profile has no resolved codec")
	}

	if _, exists := e.codecs[streamID]; exists {
		return gomedia.ErrBadParameter.Withf("stream %d already has a codec", streamID)
	}

	// On a device, when there's one whose frames the encoder takes
	var ctx *ff.AVCodecContext
	var err error
	if codec.IsEncoder() && p.Type() == profile.CodecType(ff.AVMEDIA_TYPE_VIDEO) {
		s, err := openSurfaces(codec, p.Par(), device, func(s *surfaces, format ff.AVPixelFormat, ref *ff.AVBufferRef) (err error) {
			ctx, err = openCodec(streamID, codec, p, flags, func(ctx *ff.AVCodecContext) error {
				ctx.SetPixFmt(format)
				return errors.Join(ctx.SetHWDeviceContext(ref), ctx.SetHWFramesContext(s.pool))
			})
			return err
		})
		if err != nil {
			return err
		} else if s != nil {
			e.codecs[streamID], e.surfaces[streamID] = ctx, s
			return nil
		}
	}

	if ctx, err = openCodec(streamID, codec, p, flags, nil); err != nil {
		return err
	}
	if ctx.CodecType() == ff.AVMEDIA_TYPE_SUBTITLE {
		e.subtitles[streamID] = new(subtitles)
	}
	e.codecs[streamID] = ctx
	return nil
}

// CheckEncoder returns an error when a profile's encoder doesn't take what the profile
// has, such as a size which is odd. It opens the encoder, on the device of SetHardware
// when it uses one, and closes it.
func (e *Encoder) CheckEncoder(p profile.Profile) error {
	_, err := e.TryEncoder(p)
	return err
}

// TryEncoder is CheckEncoder, and returns the profile which Chosen would
func (e *Encoder) TryEncoder(p profile.Profile) (profile.Profile, error) {
	check, err := NewEncoder(func(*ff.AVPacket) error { return nil })
	if err != nil {
		return nil, err
	}
	defer check.Close()
	e.RLock()
	check.device = e.device
	e.RUnlock()
	if err := check.Add(0, p); err != nil {
		return nil, err
	} else if c, exists := check.chosen[0]; exists {
		return c.profile, nil
	}
	return p, nil
}

// Close releases every codec context this Encoder owns, and any subtitle which
// hasn't been flushed.
func (e *Encoder) Close() error {
	e.Lock()
	defer e.Unlock()

	for _, ctx := range e.codecs {
		ff.AVCodec_free_context(ctx)
	}
	for _, s := range e.surfaces {
		s.Close()
	}
	for _, s := range e.subtitles {
		for _, packet := range s.held {
			ff.AVCodec_packet_free(packet.AVPacket)
		}
	}
	e.codecs, e.subtitles, e.surfaces, e.chosen = nil, nil, nil, nil
	return nil
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Encode sends f to the codec registered for f.Stream() and passes
// resulting packets to the Encoder's callback. Packets carry the codec's own
// timebase — rescale to a muxer's stream timebase downstream if needed.
//
// f must be an *frame.AudioFrame or *frame.VideoFrame for a stream Added
// from an audio/video profile, or a *frame.SubtitleFrame for a stream Added
// from a subtitle profile - FFmpeg encodes subtitles via a completely
// separate, legacy API with no send/receive buffering. A subtitle which has no end
// is shown until the next one, so its packet is only passed on with that one, or by
// Flush.
//
// A video frame which is on a device is only for an encoder which takes them, on the same
// device: see SetHardware. One in memory is copied there when it's needed.
func (e *Encoder) Encode(f frame.Frame) error {
	if f == nil {
		return gomedia.ErrBadParameter.With("nil frame")
	}
	ctx, err := e.contextFor(f.Stream())
	if err != nil {
		return err
	}

	switch f := f.(type) {
	case *frame.AudioFrame:
		return e.encode(ctx, f.Stream(), f.AVFrame)
	case *frame.VideoFrame:
		e.RLock()
		s := e.surfaces[f.Stream()]
		e.RUnlock()
		if s != nil {
			return e.encodeSurface(ctx, s, f)
		}
		return e.encode(ctx, f.Stream(), f.AVFrame)
	case *frame.SubtitleFrame:
		return e.encodeSubtitle(ctx, f.Stream(), f.AVSubtitle)
	default:
		return gomedia.ErrBadParameter.Withf("unsupported frame type %T", f)
	}
}

// Flush signals end-of-stream to the codec registered for streamID and
// passes any remaining buffered packets to the Encoder's callback. For a
// subtitle stream, that's the last subtitle if it has no end, which is shown for five
// seconds. This is a no-op for a stream whose codec
// isn't actually an encoder (e.g. a StreamProfile fed to Add purely to copy
// a demuxed stream's parameters/extradata onto the muxed output for a
// remux - avcodec_send_frame is only valid against a real encoder context).
func (e *Encoder) Flush(streamID int) error {
	ctx, err := e.contextFor(streamID)
	if err != nil {
		return err
	}
	if ctx.CodecType() == ff.AVMEDIA_TYPE_SUBTITLE {
		return e.flushSubtitles(streamID)
	}
	if codec := ctx.Codec(); codec == nil || !codec.IsEncoder() {
		return nil
	}
	return e.encode(ctx, streamID, nil)
}

// FrameSize returns the number of samples per frame the codec registered for
// streamID expects (audio only; 0 if the stream doesn't exist or the codec
// accepts variable frame sizes).
func (e *Encoder) FrameSize(streamID int) int {
	ctx, err := e.contextFor(streamID)
	if err != nil {
		return 0
	} else {
		return ctx.FrameSize()
	}
}

// Par returns codec parameters reflecting the opened codec context for
// streamID — unlike the profile originally passed to Add, this includes
// whatever the codec generated on open (e.g. OpusHead for libopus,
// AudioSpecificConfig for aac), which a muxer's AVStream needs. Caller must
// free the result with ff.AVCodec_parameters_free.
func (e *Encoder) Par(streamID int) (*ff.AVCodecParameters, error) {
	ctx, err := e.contextFor(streamID)
	if err != nil {
		return nil, err
	}

	par := ff.AVCodec_parameters_alloc()
	if par == nil {
		return nil, gomedia.ErrInternalError.With("failed to allocate codec parameters")
	}
	if err := ff.AVCodec_parameters_from_context(par, ctx); err != nil {
		ff.AVCodec_parameters_free(par)
		return nil, err
	}
	e.RLock()
	defer e.RUnlock()
	if s, exists := e.surfaces[streamID]; exists {
		// What's in the file is the same as from memory
		par.SetPixelFormat(s.format)
	}
	return par, nil
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// openCodec opens an encoder for a profile. The function, if any, is called before it's
// opened.
func openCodec(streamID int, codec *ff.AVCodec, p profile.Profile, flags []ff.AVCodecFlag, fn func(*ff.AVCodecContext) error) (*ff.AVCodecContext, error) {
	ctx := ff.AVCodec_alloc_context(codec)
	if ctx == nil {
		return nil, gomedia.ErrInternalError.With("failed to allocate codec context")
	}
	if err := setCodec(ctx, streamID, codec, p, flags, fn); err != nil {
		ff.AVCodec_free_context(ctx)
		return nil, err
	}
	return ctx, nil
}

// setCodec sets up an encoder for a profile, and opens it
func setCodec(ctx *ff.AVCodecContext, streamID int, codec *ff.AVCodec, p profile.Profile, flags []ff.AVCodecFlag, fn func(*ff.AVCodecContext) error) error {
	// Copy codec parameters (bitrate, sample rate/format, channel layout, ...)
	if err := ff.AVCodec_parameters_to_context(ctx, p.Par()); err != nil {
		return err
	}

	// Which the codec parameters of a profile don't have
	if v, ok := p.(*profile.VideoProfile); ok {
		if err := setHDR(ctx, v.Color); err != nil {
			return err
		}
	}

	// Set timebase if specified. Subtitle profiles have no natural rate to
	// derive one from (TimeBase always returns nil), but some subtitle
	// encoders (e.g. "ass") still refuse to open without one set.
	if timebase := p.TimeBase(); timebase != nil {
		ctx.SetTimeBase(*timebase)
	} else if p.Type() == profile.CodecType(ff.AVMEDIA_TYPE_SUBTITLE) {
		ctx.SetTimeBase(subtitleTimeBase)
	}

	// The encoders of text subtitles need a style
	if p.Type() == profile.CodecType(ff.AVMEDIA_TYPE_SUBTITLE) {
		if err := ctx.SetSubtitleHeader(subtitleHeader); err != nil {
			return err
		}
	}

	// Apply any codec flags before opening the codec context
	for _, flag := range flags {
		ctx.SetFlags(ctx.Flags() | flag)
	}
	if fn != nil {
		if err := fn(ctx); err != nil {
			return err
		}
	}

	// Build the codec-specific options dictionary from the profile
	dict, err := dictFromOpts(p.Options())
	if err != nil {
		return err
	}
	defer ff.AVUtil_dict_free(dict)

	// Open the codec, consuming recognized options from the dictionary
	if err := ff.AVCodec_open(ctx, codec, dict); err != nil {
		return err
	}

	// Any keys left in the dictionary were not recognized by the codec
	if keys := ff.AVUtil_dict_keys(dict); len(keys) > 0 {
		return gomedia.ErrBadParameter.Withf("invalid codec options for stream %d: %v", streamID, keys)
	}
	return nil
}

func (e *Encoder) contextFor(streamID int) (*ff.AVCodecContext, error) {
	e.RLock()
	defer e.RUnlock()

	ctx, exists := e.codecs[streamID]
	if !exists {
		return nil, gomedia.ErrBadParameter.Withf("no codec registered for stream %d", streamID)
	} else {
		return ctx, nil
	}
}

func (e *Encoder) encode(ctx *ff.AVCodecContext, streamID int, frame *ff.AVFrame) error {
	// Send the frame to the encoder (nil frame flushes). EAGAIN means the
	// encoder's internal queue is full - per FFmpeg's documented send/receive
	// API, drain pending packets and retry, rather than treating it as a
	// hard failure.
	for {
		err := ff.AVCodec_send_frame(ctx, frame)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		if err := e.drainPackets(ctx, streamID); err != nil {
			return err
		}
	}

	// Write out the packets
	result := e.drainPackets(ctx, streamID)

	// Signal end of packet batch
	if result == nil {
		result = e.fn(nil)
	}

	return result
}

// drainPackets repeatedly calls avcodec_receive_packet and passes each
// packet to the Encoder's callback, until the encoder has no more packets
// ready (EAGAIN) or is fully flushed (EOF). Returns io.EOF if the callback
// requested an early stop, or any other error from receiving a packet or
// from the callback.
func (e *Encoder) drainPackets(ctx *ff.AVCodecContext, streamID int) error {
	for {
		// Allocate a new packet for each iteration to avoid race conditions
		// if the callback queues the packet pointer
		packet := ff.AVCodec_packet_alloc()
		if packet == nil {
			return errors.New("failed to allocate packet")
		}

		if err := ff.AVCodec_receive_packet(ctx, packet); errors.Is(err, syscall.EAGAIN) || errors.Is(err, io.EOF) {
			ff.AVCodec_packet_free(packet)
			return nil
		} else if err != nil {
			ff.AVCodec_packet_free(packet)
			return err
		}

		// The packet's timestamps are in the codec's timebase, which a muxer
		// rescales from, as its stream's timebase may differ
		packet.SetStreamIndex(streamID)
		packet.SetTimeBase(ctx.TimeBase())

		// A video encoder may not set a packet's duration, but a muxer such
		// as mp4 needs one for the last packet, or the stream ends before
		// it, so it's one frame: at the codec's frame rate if it's set, or
		// one tick of its timebase, which a video profile sets to one frame
		if packet.Duration() == 0 && ctx.CodecType() == ff.AVMEDIA_TYPE_VIDEO {
			if rate := ctx.Framerate(); rate.Num() > 0 && rate.Den() > 0 {
				packet.SetDuration(ff.AVUtil_rational_rescale_q(1, ff.AVUtil_rational_invert(rate), ctx.TimeBase()))
			} else {
				packet.SetDuration(1)
			}
		}

		err := e.fn(packet)
		ff.AVCodec_packet_free(packet)

		if errors.Is(err, io.EOF) {
			return io.EOF
		} else if err != nil {
			return err
		}
	}
}

// encodeSubtitle encodes sub using FFmpeg's legacy, non-streaming subtitle
// API (one call in, at most one packet out - no send/receive buffering, so
// unlike encode there is no per-call retry loop).
func (e *Encoder) encodeSubtitle(ctx *ff.AVCodecContext, streamID int, sub *ff.AVSubtitle) error {
	// The encoders only take a subtitle which is shown from its own time, so
	// encode one which is, with the same contents. An end which isn't known is
	// the largest there is.
	codec := ctx.Codec().ID()
	start, end := sub.StartDisplayTime(), sub.EndDisplayTime()
	open := end <= start || end == math.MaxUint32
	if open {
		end = math.MaxUint32
	} else {
		end -= start
	}
	shown := *sub
	shown.SetPTS(sub.PTS() + int64(start)*1000)
	shown.SetStartDisplayTime(0)
	shown.SetEndDisplayTime(end)
	sub = &shown

	// It ends those before it which have no end. One with nothing in it only does
	// that, other than for DVB, where it's encoded to clear the screen
	pts := sub.PTS() / 1000
	if sub.NumRects() == 0 && codec != ff.AV_CODEC_ID_DVB_SUBTITLE {
		return e.writeSubtitles(streamID, pts, nil)
	}

	e.RLock()
	event := e.subtitles[streamID].events
	e.RUnlock()
	if text, ok := subtitleEvent(sub, codec, event); ok {
		sub = ff.NewSubtitle(sub.PTS())
		defer ff.AVSubtitle_free(sub)
		if err := sub.SetASS(text, 0, end); err != nil {
			return err
		}
	}

	buf := make([]byte, subtitleBufferSize)
	n, err := ff.AVCodec_encode_subtitle(ctx, buf, sub)
	if err != nil {
		return err
	}
	if n == 0 {
		return e.writeSubtitles(streamID, pts, nil)
	}

	packet := ff.AVCodec_packet_alloc()
	if packet == nil {
		return errors.New("failed to allocate packet")
	}

	if err := ff.AVCodec_packet_from_data(packet, buf[:n]); err != nil {
		ff.AVCodec_packet_free(packet)
		return err
	}

	// AVSubtitle's PTS is documented as being in AV_TIME_BASE (microsecond)
	// units, but the packet uses subtitleTimeBase (milliseconds) - the same
	// timebase Encoder.Add gave the codec context, and Writer.open gives the
	// muxed AVStream, so no further rescaling is needed downstream.
	packet.SetStreamIndex(streamID)
	packet.SetPts(pts)
	packet.SetDts(pts)
	packet.SetTimeBase(subtitleTimeBase)
	if !open {
		packet.SetDuration(int64(end))
	} else if codec == ff.AV_CODEC_ID_DVB_SUBTITLE {
		// Each is shown until the next anyway, so it doesn't need to be held
		open = false
	}
	return e.writeSubtitles(streamID, pts, &subtitlePacket{packet, open})
}

// writeSubtitles ends the held packets which have no end and are before pts, adds a
// packet which may be nil, and passes on those which are before any without an end.
func (e *Encoder) writeSubtitles(streamID int, pts int64, packet *subtitlePacket) error {
	e.Lock()
	s := e.subtitles[streamID]
	for i, held := range s.held {
		if held.open && held.Pts() < pts {
			held.SetDuration(pts - held.Pts())
			s.held[i].open = false
		}
	}
	if packet != nil {
		s.held = append(s.held, *packet)
		s.events++
	}
	ready := s.held
	if i := slices.IndexFunc(s.held, func(p subtitlePacket) bool { return p.open }); i >= 0 {
		ready = s.held[:i]
	}
	s.held = slices.Clone(s.held[len(ready):])
	e.Unlock()
	return e.passSubtitles(ready)
}

// flushSubtitles passes on the packets which are held
func (e *Encoder) flushSubtitles(streamID int) error {
	e.Lock()
	s := e.subtitles[streamID]
	ready := s.held
	s.held = nil
	e.Unlock()
	if len(ready) == 0 {
		return nil
	}
	for _, packet := range ready {
		if packet.open {
			packet.SetDuration(subtitleLast)
		}
	}
	return e.passSubtitles(ready)
}

// passSubtitles passes packets to the callback, then nil, and frees them
func (e *Encoder) passSubtitles(packets []subtitlePacket) error {
	defer func() {
		for _, packet := range packets {
			ff.AVCodec_packet_free(packet.AVPacket)
		}
	}()
	for _, packet := range packets {
		if err := e.fn(packet.AVPacket); errors.Is(err, io.EOF) {
			return io.EOF
		} else if err != nil {
			return err
		}
	}
	return e.fn(nil)
}

// subtitleEvent returns the text of a subtitle as an ASS event for a codec, which is
// all the encoders take, and false if it isn't one of text. The event has its own number
// in the stream, as players leave out one whose number they've had.
func subtitleEvent(sub *ff.AVSubtitle, codec ff.AVCodecID, event int) (string, bool) {
	rects := sub.Rects()
	if len(rects) != 1 {
		return "", false
	}
	fields := []string{"", "0", "Default", "", "0", "0", "0", "", rects[0].Text()}
	switch rects[0].Type() {
	case ff.SUBTITLE_TEXT:
		escape := plainText
		if codec == ff.AV_CODEC_ID_ASS || codec == ff.AV_CODEC_ID_SSA {
			escape = assText
		}
		fields[8] = escape.Replace(fields[8])
	case ff.SUBTITLE_ASS:
		if fields = strings.SplitN(rects[0].Text(), ",", 9); len(fields) != 9 {
			return "", false
		}
	default:
		return "", false
	}
	fields[0] = strconv.Itoa(event)
	switch codec {
	case ff.AV_CODEC_ID_WEBVTT:
		fields[8] = cueText(fields[8], webvttText)
	case ff.AV_CODEC_ID_SUBRIP:
		fields[8] = cueText(fields[8], srtText)
	}
	return strings.Join(fields, ","), true
}

// webvttText and srtText escape the text of a cue. SRT has no escapes, and FFmpeg even
// takes "< b >" as a tag, so there's a word joiner, which isn't visible, after a bracket.
var (
	webvttText = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	srtText    = strings.NewReplacer("<", "<\u2060")
)

// cueText escapes the text of an ASS event, but not its codes, for a format where an
// empty line ends a subtitle. Any at the end are removed, and others have a space.
func cueText(text string, escape *strings.Replacer) string {
	var lines []string
	var line strings.Builder
	empty := true
	end := func() {
		if empty {
			line.WriteRune('\u00a0')
		}
		lines = append(lines, line.String())
		line.Reset()
	}
	for text = strings.TrimRight(text, " \r\n"); text != ""; {
		// Codes are in braces, and are in the text up to the next line
		if strings.HasPrefix(text, "{\\") {
			n := strings.IndexByte(text, '}') + 1
			if n == 0 {
				n = len(text)
			}
			line.WriteString(text[:n])
			text = text[n:]
			continue
		}
		if strings.HasPrefix(text, "\\N") || strings.HasPrefix(text, "\\n") {
			end()
			text, empty = text[2:], true
			continue
		}
		n := len(text)
		for _, code := range []string{"{\\", "\\N", "\\n"} {
			if i := strings.Index(text, code); i >= 0 {
				n = min(n, i)
			}
		}
		line.WriteString(escape.Replace(text[:n]))
		empty = empty && strings.TrimSpace(text[:n]) == ""
		text = text[n:]
	}

	// Codes on empty lines at the end only close others, which the encoders do
	if !empty {
		end()
	}
	for len(lines) > 0 && lines[len(lines)-1] == "\u00a0" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\\N")
}

// setHDR gives an encoder which isn't open the HDR10 metadata of a profile. It's also
// written by the container, for one which can.
func setHDR(ctx *ff.AVCodecContext, color profile.Color) error {
	if color.MasteringDisplay != nil {
		if m, err := hdr.ParseMasteringDisplay(*color.MasteringDisplay); err != nil {
			return err
		} else if err := ctx.SetMasteringDisplay(m); err != nil {
			return err
		}
	}
	if color.ContentLight != nil {
		if m, err := hdr.ParseContentLight(*color.ContentLight); err != nil {
			return err
		} else if err := ctx.SetContentLight(m); err != nil {
			return err
		}
	}
	return nil
}
