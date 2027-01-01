package reader

import (
	"context"
	"errors"
	"fmt"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// DecoderOpt is an option for NewDecoder
type DecoderOpt func(*decoderOpts) error

type decoderOpts struct {
	hardware bool
	device   *hardware.Device // Or nil for a default one
	streams  []int            // Or empty for all of them
	required bool
	download bool
	extra    int
}

// accel is a video stream which is given to a device to decode
type accel struct {
	stream  *ff.AVStream
	info    hardware.Info
	decoded bool           // Whether there's been a frame, after which it stays with its decoder
	held    []*ff.AVPacket // Those sent until then, to decode in software if it fails
	size    int            // Of the data in them

	// Software, when it's tried beside the device
	software *ff.AVCodecContext
	invalid  int   // Packets in a row which it rejected
	chosen   bool  // Whether it's what decodes the stream
	failed   error // When it rejected so many that it would have ended the stream
	reason   error // Why the device doesn't
}

// decodedWith is what a stream is decoded with: a device, or software when there's a reason
type decodedWith struct {
	info   hardware.Info
	reason error
}

//////////////////////////////////////////////////////////////////////////////
// GLOBALS

// The most packets, and bytes, which are held until a stream's first frame, when software
// is tried. It's more packets than a decoder keeps back to put frames in order, which is
// 16 frames, or twice as many fields, and about two seconds, as the other streams go on.
const (
	maxHeldPackets = 64
	maxHeldBytes   = 64 << 20
)

// errClosed is when the device of WithHardware is closed
var errClosed = gomedia.ErrBadParameter.With("the device is closed")

//////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// WithHardware decodes video on a device, or in software when the device can't decode
// the stream: the decoder's Hardware method says which. It's for the streams whose
// indexes are given, or every video stream when there are none.
//
// When the device is nil, it's the first which hardware.DefaultDecoder opens for the
// codec. It's opened each time Reader.Decode is called, so give a device to a program
// which seeks often. The caller closes the device it gives, after Reader.Decode returns.
//
// The frames stay on the device, for a filter or an encoder there, so they have no
// pixels in memory: see WithDownload, or a frame's own Download.
func WithHardware(device *hardware.Device, streams ...int) DecoderOpt {
	return func(o *decoderOpts) error {
		o.hardware, o.device, o.streams = true, device, slices.Clone(streams)
		return nil
	}
}

// WithRequired makes it an error when a stream can't be decoded on the device of
// WithHardware, rather than decoding it in software. It's ErrNotFound when there's no
// device, and ErrNotImplemented when the device can't decode the stream.
func WithRequired() DecoderOpt {
	return func(o *decoderOpts) error {
		o.required = true
		return nil
	}
}

// WithDownload copies each frame which is decoded on the device of WithHardware to
// memory, so that frames are the same as those decoded in software, but for their pixel
// format, which is often NV12, or P010LE for 10-bit.
func WithDownload() DecoderOpt {
	return func(o *decoderOpts) error {
		o.download = true
		return nil
	}
}

// WithExtraFrames sets how many frames are kept at once after the function they're
// passed to returns, such as by an encoder. Some devices have a fixed number of frames,
// and can't decode any more while they're all in use.
func WithExtraFrames(frames int) DecoderOpt {
	return func(o *decoderOpts) error {
		if frames < 0 {
			return gomedia.ErrBadParameter.Withf("invalid number of frames %d", frames)
		}
		o.extra = frames
		return nil
	}
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Hardware returns the device which a stream's last frame was decoded on, or an error
// which says why it was decoded in software. The error is ErrNotFound when there's no
// device, or no frame yet, and ErrNotImplemented when the device can't decode it, or
// WithHardware isn't for the stream. It's still there after Reader.Decode returns.
func (d *Decoder) Hardware(stream int) (hardware.Info, error) {
	d.RLock()
	defer d.RUnlock()
	if with, exists := d.with[stream]; exists {
		return with.info, with.reason
	} else if d.include[stream] && d.opts.wants(stream) {
		return hardware.Info{}, gomedia.ErrNotFound.Withf("stream %d has no frames yet", stream)
	}
	return hardware.Info{}, gomedia.ErrNotImplemented.Withf("stream %d isn't decoded with hardware", stream)
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// wants returns whether a stream is to be decoded on a device, if it's video
func (o *decoderOpts) wants(stream int) bool {
	return o.hardware && (len(o.streams) == 0 || slices.Contains(o.streams, stream))
}

// openHardware opens a stream's codec to decode on a device. The devices are the default
// ones which are open, and it adds any it opens.
func (d *Decoder) openHardware(stream *ff.AVStream, devices *[]*hardware.Device) error {
	id, index := stream.CodecPar().CodecID(), stream.Index()
	device := d.opts.device
	if device == nil {
		var err error
		if device, err = defaultDevice(id, devices); err != nil {
			return err
		}
	}
	ref := device.Context()
	if ref == nil {
		return errClosed
	}
	defer ff.AVUtil_buffer_unref(ref)

	codec, format := device.Decoder(id)
	if codec == nil {
		return gomedia.ErrNotImplemented.Withf("FFmpeg can't decode %v with %v", id.Name(), device.Type())
	}
	// It isn't required here, as FFmpeg then says the data's invalid
	ctx, err := d.openStream(stream, codec, func(ctx *ff.AVCodecContext) error {
		ctx.SetExtraHWFrames(d.opts.extra)
		return errors.Join(ctx.SetHWDeviceContext(ref), ctx.SetHWFormat(format, false))
	})
	if errors.Is(err, gomedia.ErrBadParameter) || errors.Is(err, gomedia.ErrInternalError) {
		return err
	} else if err != nil {
		return hardwareError(device.Info(), err)
	}
	d.codecs[index] = ctx
	d.accel[index] = &accel{stream: stream, info: device.Info()}
	return nil
}

// defaultDevice returns one of the devices which can decode a codec, or opens another
func defaultDevice(codec ff.AVCodecID, devices *[]*hardware.Device) (*hardware.Device, error) {
	for _, device := range *devices {
		if decoder, _ := device.Decoder(codec); decoder != nil {
			return device, nil
		}
	}
	device, err := hardware.DefaultDecoder(codec)
	if err != nil {
		return nil, err
	}
	*devices = append(*devices, device)
	return device, nil
}

// decodeHardware is decodeFrame for a stream which is given to a device, and hasn't had a
// frame yet. When the device can't decode it, FFmpeg mostly does in software instead, but
// not always: its AV1 decoder can't. Then the packets so far are decoded in software here.
//
// When there have been many packets without a frame or an error, software decodes them
// beside the device, and whichever has the first frame decodes the rest. There may be no
// frames to decode, such as when the codec's options skip them, or before a keyframe.
func (d *Decoder) decodeHardware(ctx context.Context, a *accel, codec *ff.AVCodecContext, stream int, packet *ff.AVPacket) error {
	if packet != nil && a.software == nil {
		if err := a.hold(packet); err != nil {
			return err
		}
	}
	rejected := d.rejected(stream) // Before it's the end, which a codec accepts
	err := d.decodeFrame(codec, stream, packet)
	if a.decoded {
		a.release()
		return err
	}
	switch {
	case err != nil:
		a.reason = hardwareError(a.info, err)
	case rejected || d.rejected(stream):
		a.reason = hardwareError(a.info, ff.AVError(ff.AVERROR_INVALIDDATA))
	default:
		a.reason = gomedia.ErrNotImplemented.Withf("%v decoded no frames", a.info.Type)
	}
	if err != nil && d.opts.required {
		return a.reason
	} else if err == nil && packet != nil && a.software == nil && len(a.held) < maxHeldPackets && a.size < maxHeldBytes {
		return nil
	}

	// Software has the packets so far, and keeps what it has of them for the next ones
	packets := []*ff.AVPacket{packet}
	if a.software == nil {
		d.RLock()
		software, failed := d.openSoftware(a.stream)
		d.RUnlock()
		if failed != nil {
			return errors.Join(a.reason, failed)
		}
		a.software = software
		if packets = a.held; packet == nil {
			packets = append(packets, nil)
		}
		defer a.releaseHeld()
	}
	if err != nil {
		if err := d.useSoftware(a); err != nil {
			return err
		}
	}
	for _, packet := range packets {
		if err := ctx.Err(); err != nil {
			return err
		} else if a.chosen {
			if err := d.decode(ctx, stream, packet); err != nil {
				return err
			}
		} else if !d.includes(stream) {
			return nil
		} else if err := d.decodeFrame(a.software, stream, packet); err != nil && a.chosen {
			return err
		} else if a.failed == nil && errors.Is(err, ff.AVError(ff.AVERROR_INVALIDDATA)) {
			a.failed = err // The device may still decode it
		}
	}
	if packet == nil && !a.chosen {
		return a.failed
	}
	return nil
}

// useSoftware decodes the rest of a stream with its software decoder, in place of the
// device's, or returns the reason when the device is required
func (d *Decoder) useSoftware(a *accel) error {
	d.Lock()
	defer d.Unlock()
	a.chosen = true
	if d.opts.required {
		return a.reason
	}
	stream := a.stream.Index()
	ff.AVCodec_free_context(d.codecs[stream])
	d.codecs[stream], a.software = a.software, nil
	d.with[stream] = decodedWith{reason: a.reason}
	d.invalid[stream] = a.invalid
	delete(d.accel, stream)
	return nil
}

// isDecoderOption returns whether any decoder for a codec has an option of its own
func isDecoderOption(id ff.AVCodecID, name string) bool {
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if class := codec.PrivClass(); class == nil || codec.ID() != id || !ff.AVCodec_is_decoder(codec) {
			continue
		} else if slices.ContainsFunc(ff.AVUtil_opt_list_from_class(class), func(opt *ff.AVOption) bool {
			return opt != nil && opt.Type() != ff.AV_OPT_TYPE_CONST && opt.Name() == name
		}) {
			return true
		}
	}
	return false
}

// prepare notes what a frame was decoded with, and returns the frame to pass on, which
// is a copy in memory if that's wanted. The frame is closed when it isn't the one returned.
func (d *Decoder) prepare(a *accel, f *frame.VideoFrame) (*frame.VideoFrame, error) {
	with := decodedWith{info: a.info}
	if !f.IsHardware() {
		with = decodedWith{reason: gomedia.ErrNotImplemented.Withf("%v can't decode the stream, which is %v", a.info.Type, f.PixFmt())}
		if d.opts.required {
			f.Close()
			return nil, with.reason
		}
	} else if d.opts.download {
		memory, err := f.Download()
		f.Close()
		if err != nil {
			return nil, err
		}
		f = memory
	}
	a.decoded = true

	d.Lock()
	defer d.Unlock()
	d.with[a.stream.Index()] = with
	return f, nil
}

// includes returns whether a stream is still decoded, which it isn't once it's removed
func (d *Decoder) includes(stream int) bool {
	d.RLock()
	defer d.RUnlock()
	return d.include[stream]
}

// rejected returns whether the last packets of a stream were invalid data to its codec
func (d *Decoder) rejected(stream int) bool {
	d.RLock()
	defer d.RUnlock()
	return d.invalid[stream] > 0
}

// hold keeps a reference to a packet
func (a *accel) hold(packet *ff.AVPacket) error {
	ref := ff.AVCodec_packet_clone(packet)
	if ref == nil {
		return gomedia.ErrInternalError.With("failed to allocate packet")
	}
	a.held = append(a.held, ref)
	a.size += ref.Size()
	return nil
}

// release frees the packets which are held, and the software decoder when it isn't used
func (a *accel) release() {
	a.releaseHeld()
	if a.software != nil {
		ff.AVCodec_free_context(a.software)
		a.software = nil
	}
}

// releaseHeld frees the packets which are held
func (a *accel) releaseHeld() {
	for _, packet := range a.held {
		ff.AVCodec_packet_free(packet)
	}
	a.held, a.size = nil, 0
}

// hardwareError returns why a device couldn't decode a stream, which is ErrNotImplemented
func hardwareError(info hardware.Info, err error) error {
	if errors.Is(err, gomedia.ErrNotImplemented) {
		return err
	}
	return fmt.Errorf("%w: %v can't decode the stream: %w", gomedia.ErrNotImplemented, info.Type, err)
}
