package reader

import (
	"context"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"sync"
	"syscall"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// Packet is a packet of a stream, as it's stored in a file, before it's decoded
type Packet = ff.AVPacket

// PacketFn is called for each packet read by Reader.Decode. Returning io.EOF
// stops decoding early without being treated as an error.
type PacketFn func(*Packet) error

// FrameFn is called for each frame a Decoder produces - an *frame.AudioFrame
// or *frame.VideoFrame for audio/video streams, or a *frame.SubtitleFrame
// for subtitle streams (which FFmpeg decodes via a completely separate,
// legacy API). Returning io.EOF stops decoding early without being treated
// as an error.
type FrameFn func(frame.Frame) error

// Decoder decodes packets from a set of registered streams into frames,
// passing each frame to fn. Pass a Decoder to Reader.Decode alongside a
// PacketFn to decode selected streams while still seeing every packet.
//
// Streams are opted in with Add. A stream that isn't registered is
// discarded from the decoder's point of view: Reader.Decode still passes
// its packets to the PacketFn (if any), but they are never sent to a codec.
type Decoder struct {
	sync.RWMutex
	fn      FrameFn
	opts    decoderOpts
	include map[int]bool
	options map[int][]string // codec options for each stream, as key=value
	codecs  map[int]*ff.AVCodecContext
	headers map[int]string // of the subtitle streams, which have their styles
	invalid map[int]int    // packets in a row which each stream's codec rejected as invalid data
	accel   map[int]*accel // the streams which are given to a device
	with    map[int]decodedWith
}

//////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxInvalidPackets is how many packets in a row a stream's codec rejects as
// invalid data before decoding fails, as the stream isn't one the codec can
// decode. The packets before it are skipped.
const maxInvalidPackets = 100

//////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// NewDecoder creates an empty Decoder that passes every frame it decodes to
// fn. Use Add to register which streams should be decoded before passing
// the Decoder to Reader.Decode. It decodes in software, unless there's the
// option WithHardware.
func NewDecoder(fn FrameFn, opts ...DecoderOpt) (*Decoder, error) {
	if fn == nil {
		return nil, gomedia.ErrBadParameter.With("nil callback function")
	}
	d := &Decoder{fn: fn, include: make(map[int]bool), options: make(map[int][]string)}
	for _, opt := range opts {
		if err := opt(&d.opts); err != nil {
			return nil, err
		}
	}
	if d.opts.required && !d.opts.hardware {
		return nil, gomedia.ErrBadParameter.With("WithRequired needs WithHardware")
	}
	return d, nil
}

// Add registers stream for decoding. Streams which are never registered
// are left alone by Reader.Decode - this is how you discard a stream from
// frame decoding without affecting the PacketFn. The options are codec
// options as key=value pairs, such as "skip_frame=nokey" to only decode
// keyframes.
//
// With hardware, the options can be of any of FFmpeg's decoders for the codec, and only
// have an effect when it's the one which is used. AV1 has others on a device than in
// software.
func (d *Decoder) Add(stream int, opts ...string) error {
	d.Lock()
	defer d.Unlock()

	if d.include[stream] {
		return gomedia.ErrBadParameter.Withf("stream %d already registered", stream)
	}
	d.include[stream] = true
	d.options[stream] = opts
	return nil
}

// Remove stops decoding a stream, which may be while Reader.Decode is reading,
// from any goroutine: its next packets are left alone, as if it was never
// registered. Removing one which isn't registered does nothing.
func (d *Decoder) Remove(stream int) {
	d.Lock()
	defer d.Unlock()
	delete(d.include, stream)
	delete(d.options, stream)
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS - used by Reader.Decode

// open allocates and opens a codec context for each stream registered with
// Add, using that stream's own codec parameters and timebase.
func (d *Decoder) open(input *ff.AVFormatContext) error {
	d.Lock()
	defer d.Unlock()

	d.codecs = make(map[int]*ff.AVCodecContext, len(d.include))
	d.headers = make(map[int]string)
	d.invalid = make(map[int]int, len(d.include))
	d.accel = make(map[int]*accel)
	d.with = make(map[int]decodedWith)

	// The codecs keep the devices open
	var devices []*hardware.Device
	defer func() {
		for _, device := range devices {
			device.Close()
		}
	}()
	for _, stream := range input.Streams() {
		index := stream.Index()
		if !d.include[index] {
			continue
		}
		if d.opts.wants(index) && stream.CodecPar().CodecType() != ff.AVMEDIA_TYPE_VIDEO {
			d.with[index] = decodedWith{reason: gomedia.ErrNotImplemented.Withf("stream %d isn't video", index)}
		} else if d.opts.wants(index) {
			err := d.openHardware(stream, &devices)
			if err == nil {
				continue
			} else if d.opts.required || errors.Is(err, errClosed) {
				return err
			}
			d.with[index] = decodedWith{reason: err}
		}
		ctx, err := d.openSoftware(stream)
		if err != nil {
			return err
		}
		d.codecs[index] = ctx
		if ctx.CodecType() == ff.AVMEDIA_TYPE_SUBTITLE {
			d.headers[index] = ctx.SubtitleHeader()
		}
	}
	return nil
}

// openSoftware opens the codec which FFmpeg decodes a stream with
func (d *Decoder) openSoftware(stream *ff.AVStream) (*ff.AVCodecContext, error) {
	codec := ff.AVCodec_find_decoder(stream.CodecPar().CodecID())
	if codec == nil {
		return nil, gomedia.ErrBadParameter.Withf("no decoder found for stream %d", stream.Index())
	}
	return d.openStream(stream, codec, nil)
}

// openStream opens a codec for a stream, with the stream's codec options. The
// function, if any, is called before it's opened.
func (d *Decoder) openStream(stream *ff.AVStream, codec *ff.AVCodec, fn func(*ff.AVCodecContext) error) (*ff.AVCodecContext, error) {
	ctx := ff.AVCodec_alloc_context(codec)
	if ctx == nil {
		return nil, gomedia.ErrInternalError.With("failed to allocate codec context")
	}
	if err := ff.AVCodec_parameters_to_context(ctx, stream.CodecPar()); err != nil {
		ff.AVCodec_free_context(ctx)
		return nil, err
	}
	ctx.SetTimeBase(stream.TimeBase())
	if kind := ctx.CodecType(); kind == ff.AVMEDIA_TYPE_SUBTITLE || kind == ff.AVMEDIA_TYPE_VIDEO {
		// A subtitle's time and duration are from its packet's, and so are those of the
		// fields which some devices make frames of
		ctx.SetPktTimeBase(stream.TimeBase())
	}
	if fn != nil {
		if err := fn(ctx); err != nil {
			ff.AVCodec_free_context(ctx)
			return nil, err
		}
	}
	if err := d.openCodec(ctx, codec, d.options[stream.Index()]); err != nil {
		ff.AVCodec_free_context(ctx)
		return nil, err
	}
	return ctx, nil
}

// openCodec opens a codec context with codec options as key=value pairs,
// each split at its first "=", so a value can contain spaces. An option the
// codec doesn't recognise is an error, as FFmpeg leaves it in the dictionary. With
// hardware, it's only one when no other decoder of the codec has it either, as the
// device's decoder may not be software's.
func (d *Decoder) openCodec(ctx *ff.AVCodecContext, codec *ff.AVCodec, opts []string) error {
	if len(opts) == 0 {
		return ff.AVCodec_open(ctx, codec, nil)
	}
	dict := ff.AVUtil_dict_alloc()
	defer ff.AVUtil_dict_free(dict)
	for _, opt := range opts {
		key, value, found := strings.Cut(opt, "=")
		if !found || key == "" {
			return gomedia.ErrBadParameter.Withf("invalid codec option %q, expected key=value", opt)
		}
		if err := ff.AVUtil_dict_set(dict, key, value, ff.AV_DICT_NONE); err != nil {
			return err
		}
	}
	if err := ff.AVCodec_open(ctx, codec, dict); err != nil {
		return err
	}
	keys := ff.AVUtil_dict_keys(dict)
	if d.opts.hardware {
		keys = slices.DeleteFunc(keys, func(key string) bool { return isDecoderOption(codec.ID(), key) })
	}
	if len(keys) > 0 {
		return gomedia.ErrBadParameter.Withf("invalid codec options for %s: %v", codec.Name(), keys)
	}
	return nil
}

// close releases every codec context opened by open.
func (d *Decoder) close() error {
	d.Lock()
	defer d.Unlock()

	for _, ctx := range d.codecs {
		ff.AVCodec_free_context(ctx)
	}
	for _, a := range d.accel {
		a.release()
	}
	d.codecs, d.headers, d.invalid, d.accel = nil, nil, nil, nil
	return nil
}

// decode sends packet (or nil, to flush) to the codec registered for
// stream and passes any resulting frames to fn. If stream has no
// registered codec, this is a no-op - the stream was discarded via Add.
func (d *Decoder) decode(ctx context.Context, stream int, packet *ff.AVPacket) error {
	d.RLock()
	codec, ok := d.codecs[stream]
	included := d.include[stream]
	a := d.accel[stream]
	d.RUnlock()
	if !ok || !included {
		return nil
	}

	if codec.CodecType() == ff.AVMEDIA_TYPE_SUBTITLE {
		return d.decodeSubtitle(codec, stream, packet)
	}
	if a != nil && !a.decoded {
		return d.decodeHardware(ctx, a, codec, stream, packet)
	}
	return d.decodeFrame(codec, stream, packet)
}

// skipInvalid counts a packet of the stream which its codec rejected as
// invalid data, and returns whether it's skipped, which it is unless it's
// the maxInvalidPackets'th in a row
func (d *Decoder) skipInvalid(ctx *ff.AVCodecContext, stream int) bool {
	d.Lock()
	defer d.Unlock()
	if a := d.accel[stream]; a != nil && ctx == a.software {
		a.invalid++
		return a.invalid < maxInvalidPackets
	}
	d.invalid[stream]++
	return d.invalid[stream] < maxInvalidPackets
}

// validPacket resets the count of packets in a row of the stream which its
// codec rejected as invalid data
func (d *Decoder) validPacket(ctx *ff.AVCodecContext, stream int) {
	d.Lock()
	defer d.Unlock()
	if a := d.accel[stream]; a != nil && ctx == a.software {
		a.invalid = 0
		return
	}
	if d.invalid[stream] > 0 {
		d.invalid[stream] = 0
	}
}

// decodeFrame handles the audio/video path: send_packet/receive_frame. A
// packet the codec rejects as invalid data, such as padding after the last
// frame of an mp3, is skipped, as the ffmpeg command does, unless too many
// in a row are, when the stream can't be decoded.
func (d *Decoder) decodeFrame(ctx *ff.AVCodecContext, stream int, packet *ff.AVPacket) error {
	if err := ff.AVCodec_send_packet(ctx, packet); errors.Is(err, ff.AVError(ff.AVERROR_INVALIDDATA)) && packet != nil {
		if d.skipInvalid(ctx, stream) {
			return nil
		}
		return err
	} else if err != nil {
		return err
	}
	d.validPacket(ctx, stream)

	isVideo := ctx.CodecType() == ff.AVMEDIA_TYPE_VIDEO
	d.RLock()
	a := d.accel[stream]
	d.RUnlock()

	for {
		var f frame.Frame
		var raw *ff.AVFrame

		if isVideo {
			vf, err := frame.NewVideoFrame(stream)
			if err != nil {
				return err
			}
			f, raw = vf, vf.AVFrame
		} else {
			af, err := frame.NewAudioFrame(stream)
			if err != nil {
				return err
			}
			f, raw = af, af.AVFrame
		}

		if err := ff.AVCodec_receive_frame(ctx, raw); err != nil {
			f.Close()
			if errors.Is(err, syscall.EAGAIN) || errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		raw.SetTimeBase(ctx.TimeBase())
		if a != nil && ctx == a.software {
			// Software can decode what the device hasn't
			if err := d.useSoftware(a); err != nil {
				f.Close()
				return err
			}
			a = nil
		}
		if a != nil {
			vf, err := d.prepare(a, f.(*frame.VideoFrame))
			if err != nil {
				return err
			}
			f = vf
		}

		err := d.fn(f)
		f.Close()
		if err != nil {
			return err
		}
	}
}

// decodeSubtitle handles the subtitle path: FFmpeg decodes subtitles via a
// separate, legacy, non-streaming API (one packet in, at most one subtitle
// out - no buffering, so unlike decodeFrame there is nothing to flush). A
// packet which can't be decoded is skipped, however many there are, as the
// ffmpeg command does, so damaged subtitles don't stop the video.
func (d *Decoder) decodeSubtitle(ctx *ff.AVCodecContext, stream int, packet *ff.AVPacket) error {
	if packet == nil {
		// Subtitles don't support flushing
		return nil
	}

	if ctx.CodecID() == ff.AV_CODEC_ID_EIA_608 {
		return d.decodeCaptions(ctx, stream, packet)
	}
	return d.decodeText(ctx, stream, packet)
}

// decodeText decodes one packet of a subtitle stream
func (d *Decoder) decodeText(ctx *ff.AVCodecContext, stream int, packet *ff.AVPacket) error {
	sub, err := ff.AVCodec_decode_subtitle(ctx, packet)
	if err != nil {
		return nil
	}
	if sub == nil {
		// No subtitle produced from this packet
		return nil
	}
	if ctx.CodecID() == ff.AV_CODEC_ID_EIA_608 && sub.EndDisplayTime() == math.MaxUint32 && packet.Pts() != int64(ff.AV_NOPTS_VALUE) {
		// With its option real_time, a caption is shown from now, but FFmpeg gives it
		// the time of the one before
		sub.SetPTS(ff.AVUtil_rational_rescale_q(packet.Pts(), ctx.PktTimeBase(), ff.AVUtil_rational(1, ff.AV_TIME_BASE)))
	}

	f := frame.NewSubtitleFrame(stream, sub)
	d.RLock()
	f.SetHeader(d.headers[stream])
	d.RUnlock()
	f.SetSize(ctx.Width(), ctx.Height())
	err = d.fn(f)
	f.Close()
	return err
}

// decodeCaptions decodes a packet of closed captions, which has pairs of characters, each
// of which is sent with a frame of video. A caption is shown when the last of its pairs
// is, which can be a second after the first, but FFmpeg gives them all the time of the
// first. So they're decoded one at a time, with their own times.
func (d *Decoder) decodeCaptions(ctx *ff.AVCodecContext, stream int, packet *ff.AVPacket) error {
	const size = 3 // its field, and then the two characters
	data := packet.Bytes()

	// A frame has a pair for each of two fields
	var frames [][]byte
	var count [2]int
	for ; len(data) >= size; data = data[size:] {
		kind := data[0] & 3
		if kind > 1 {
			continue // it isn't for this decoder
		}
		n := count[kind]
		count[kind]++
		if n == len(frames) {
			frames = append(frames, nil)
		}
		frames[n] = append(frames[n], data[:size]...)
	}
	if len(frames) < 2 || packet.Pts() == int64(ff.AV_NOPTS_VALUE) {
		return d.decodeText(ctx, stream, packet)
	}

	// They're sent before the next packet is
	total := ff.AVUtil_rational_rescale_q(int64(len(frames)), ff.AVUtil_rational(1001, 30000), ctx.PktTimeBase())
	if packet.Duration() > 0 {
		total = min(total, packet.Duration())
	}
	part := ff.AVCodec_packet_alloc()
	if part == nil {
		return gomedia.ErrInternalError.With("failed to allocate packet")
	}
	defer ff.AVCodec_packet_free(part)
	for i, pairs := range frames {
		ff.AVCodec_packet_unref(part)
		if err := ff.AVCodec_packet_from_data(part, pairs); err != nil {
			return err
		}
		part.SetPts(packet.Pts() + total*int64(i)/int64(len(frames)))
		if err := d.decodeText(ctx, stream, part); err != nil {
			return err
		}
	}
	return nil
}

// flush drains any frames buffered by every registered codec, at end of
// stream.
func (d *Decoder) flush(ctx context.Context) error {
	d.RLock()
	streams := make([]int, 0, len(d.codecs))
	for stream := range d.codecs {
		streams = append(streams, stream)
	}
	d.RUnlock()

	for _, stream := range streams {
		if err := d.decode(ctx, stream, nil); err != nil {
			return err
		}
	}
	return nil
}
