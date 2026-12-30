package writer

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"sync"
	"syscall"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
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

// assText and plainText escape plain text as that of an ASS event, for the ASS
// encoders and for others. Backslashes are followed by a word joiner, which isn't
// visible, as FFmpeg's own decoders do, so they aren't taken as a code. Only ASS has an
// escape for a brace, which the others would write as it is.
var (
	assText   = strings.NewReplacer("\\", "\\\u2060", "{", "\\{{}", "\r\n", "\\N", "\n", "\\N")
	plainText = strings.NewReplacer("{\\", "{\u2060\\\u2060", "\\N", "\\\u2060N", "\\n", "\\\u2060n", "\r\n", "\\N", "\n", "\\N")
)

// Encoder is a standalone, muxer-agnostic collection of codec encoders keyed
// by caller-chosen stream ID. Unlike Writer, it never creates an AVStream or
// AVFormatContext, so each codec context here has no muxer-owned AVStream to
// free it — Encoder itself owns every context it opens and must free them in
// Close().
type Encoder struct {
	sync.RWMutex
	codecs map[int]*ff.AVCodecContext
	events map[int]int // The number of subtitles encoded for each stream
	fn     PacketFn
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
	return &Encoder{codecs: make(map[int]*ff.AVCodecContext), events: make(map[int]int), fn: fn}, nil
}

// Add opens a codec context for streamID from the given profile. Codec-
// specific options come from profile.Options(), applied the same way
// Writer applies Output.Opts to the format context. Any flags (e.g.
// AV_CODEC_FLAG_GLOBAL_HEADER, which muxers like mp4/mov require so the
// codec emits extradata instead of repeating headers in-band) are set on
// the codec context before it is opened.
func (e *Encoder) Add(streamID int, p profile.Profile, flags ...ff.AVCodecFlag) error {
	e.Lock()
	defer e.Unlock()

	if p == nil {
		return gomedia.ErrBadParameter.With("nil profile")
	}

	codec := p.Codec().Context()
	if codec == nil {
		return gomedia.ErrBadParameter.With("profile has no resolved codec")
	}

	if _, exists := e.codecs[streamID]; exists {
		return gomedia.ErrBadParameter.Withf("stream %d already has a codec", streamID)
	}

	ctx := ff.AVCodec_alloc_context(codec)
	if ctx == nil {
		return gomedia.ErrInternalError.With("failed to allocate codec context")
	}

	// Copy codec parameters (bitrate, sample rate/format, channel layout, ...)
	if err := ff.AVCodec_parameters_to_context(ctx, p.Par()); err != nil {
		ff.AVCodec_free_context(ctx)
		return err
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
			ff.AVCodec_free_context(ctx)
			return err
		}
	}

	// Apply any codec flags before opening the codec context
	for _, flag := range flags {
		ctx.SetFlags(ctx.Flags() | flag)
	}

	// Build the codec-specific options dictionary from the profile
	dict, err := dictFromOpts(p.Options())
	if err != nil {
		ff.AVCodec_free_context(ctx)
		return err
	}
	defer ff.AVUtil_dict_free(dict)

	// Open the codec, consuming recognized options from the dictionary
	if err := ff.AVCodec_open(ctx, codec, dict); err != nil {
		ff.AVCodec_free_context(ctx)
		return err
	}

	// Any keys left in the dictionary were not recognized by the codec
	if keys := ff.AVUtil_dict_keys(dict); len(keys) > 0 {
		ff.AVCodec_free_context(ctx)
		return gomedia.ErrBadParameter.Withf("invalid codec options for stream %d: %v", streamID, keys)
	}

	e.codecs[streamID] = ctx
	return nil
}

// Close releases every codec context this Encoder owns.
func (e *Encoder) Close() error {
	e.Lock()
	defer e.Unlock()

	for _, ctx := range e.codecs {
		ff.AVCodec_free_context(ctx)
	}
	e.codecs = nil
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
// separate, legacy API with no send/receive buffering.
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
		return e.encode(ctx, f.Stream(), f.AVFrame)
	case *frame.SubtitleFrame:
		return e.encodeSubtitle(ctx, f.Stream(), f.AVSubtitle)
	default:
		return gomedia.ErrBadParameter.Withf("unsupported frame type %T", f)
	}
}

// Flush signals end-of-stream to the codec registered for streamID and
// passes any remaining buffered packets to the Encoder's callback. This is
// a no-op for a subtitle stream (subtitles use a legacy API with no
// buffering, so there is nothing to flush) and for a stream whose codec
// isn't actually an encoder (e.g. a StreamProfile fed to Add purely to copy
// a demuxed stream's parameters/extradata onto the muxed output for a
// remux - avcodec_send_frame is only valid against a real encoder context).
func (e *Encoder) Flush(streamID int) error {
	ctx, err := e.contextFor(streamID)
	if err != nil {
		return err
	}
	if ctx.CodecType() == ff.AVMEDIA_TYPE_SUBTITLE {
		return nil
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
	return par, nil
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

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
// unlike encode there is no flush concept and no per-call retry loop).
func (e *Encoder) encodeSubtitle(ctx *ff.AVCodecContext, streamID int, sub *ff.AVSubtitle) error {
	// The encoders only take a subtitle which is shown from its own time, so
	// encode one which is, with the same contents. An end which isn't known is
	// the largest there is.
	var duration uint32
	if start, end := sub.StartDisplayTime(), sub.EndDisplayTime(); end > start && end != math.MaxUint32 {
		duration = end - start
	}
	shown := *sub
	shown.SetPTS(sub.PTS() + int64(sub.StartDisplayTime())*1000)
	shown.SetStartDisplayTime(0)
	shown.SetEndDisplayTime(duration)
	sub = &shown

	// Plain text is converted to an ASS event, which is all the encoders take
	e.Lock()
	event := e.events[streamID]
	e.events[streamID]++
	e.Unlock()
	if rects := sub.Rects(); len(rects) == 1 && rects[0].Type() == ff.SUBTITLE_TEXT {
		escape := plainText
		if id := ctx.Codec().ID(); id == ff.AV_CODEC_ID_ASS || id == ff.AV_CODEC_ID_SSA {
			escape = assText
		}
		text := fmt.Sprintf("%d,0,Default,,0,0,0,,%s", event, escape.Replace(rects[0].Text()))
		sub = ff.NewSubtitle(sub.PTS())
		defer ff.AVSubtitle_free(sub)
		if err := sub.SetASS(text, 0, duration); err != nil {
			return err
		}
	}

	buf := make([]byte, subtitleBufferSize)
	n, err := ff.AVCodec_encode_subtitle(ctx, buf, sub)
	if err != nil {
		return err
	}
	if n == 0 {
		return e.fn(nil)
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
	packet.SetPts(sub.PTS() / 1000)
	packet.SetDts(sub.PTS() / 1000)
	packet.SetTimeBase(subtitleTimeBase)
	packet.SetDuration(int64(duration))

	err = e.fn(packet)
	ff.AVCodec_packet_free(packet)

	if errors.Is(err, io.EOF) {
		return io.EOF
	} else if err != nil {
		return err
	}
	return e.fn(nil)
}
