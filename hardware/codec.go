package hardware

import (
	"embed"
	"errors"
	"io"
	"path"
	"slices"
	"strings"
	"syscall"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	types "github.com/mutablelogic/go-media/internal/types"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Codec is a decoder or an encoder which works with a device
type Codec struct {
	Name    string   `json:"name"`    // FFmpeg's name for it, such as "h264_nvenc", or "h264", whose decoder is the same one as in software
	Codec   string   `json:"codec"`   // What it decodes or encodes, such as "h264"
	Encoder bool     `json:"encoder"` // Whether it's an encoder
	Formats []string `json:"formats"` // Pixel formats of the pictures on the device, such as "nv12", or "p010le" for 10-bit
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// samples has a picture in each codec, or two when it has 10-bit ones, which are named
// after it. FFmpeg's test source made them: see README.md.
//
//go:embed samples/*.bin
var samples embed.FS

// encodeFormats are the formats which encoders are tried with
var encodeFormats = []ff.AVPixelFormat{
	ff.AV_PIX_FMT_NV12, ff.AV_PIX_FMT_P010LE, ff.AV_PIX_FMT_P210LE, ff.AV_PIX_FMT_YUV444P,
}

// skipped are codecs which aren't tried. FFmpeg 8.1's ProRes encoder for Vulkan crashes
// with Mesa's software driver, which would end the program.
var skipped = []string{"prores_ks_vulkan"}

////////////////////////////////////////////////////////////////////////////////
// STRINGIFY

func (c Codec) String() string {
	return types.Stringify(c)
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Codecs returns the decoders and encoders which work with the device, found by decoding
// and encoding a picture with each. That can take a few seconds the first time, and is
// remembered until the device is closed, so a codec which was only busy is found when it's
// opened again. It returns nil once the device is closed.
//
// The pictures are H.264, HEVC, AV1, VP8, VP9, MPEG-2, MPEG-4 and Motion JPEG, so a
// decoder of anything else isn't found, and nor is prores_ks_vulkan, which can crash.
func (d *Device) Codecs() []Codec {
	// Close can't then release it while it's used
	ref := d.Context()
	if ref == nil {
		return nil
	}
	defer ff.AVUtil_buffer_unref(ref)

	d.once.Do(func() {
		d.codecs = findCodecs(ref, ff.AVHWDeviceType(d.info.Type))
	})
	result := slices.Clone(d.codecs)
	for i := range result {
		result[i].Formats = slices.Clone(result[i].Formats)
	}
	return result
}

// Decoder returns FFmpeg's decoder for a codec which uses the device's type, and the
// pixel format of its frames, for the bindings, or nil when there's none. It may not be
// the one which FFmpeg decodes with in software, such as for AV1. The device itself may
// not be able to decode the codec, or not every profile and size of it.
func (d *Device) Decoder(codec ff.AVCodecID) (*ff.AVCodec, ff.AVPixelFormat) {
	return findDecoder(codec, d.info.Type)
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// findDecoder returns the first decoder for a codec which uses a type of device, and the
// format of its frames. FFmpeg's choice for the codec is before any others.
func findDecoder(id ff.AVCodecID, t Type) (*ff.AVCodec, ff.AVPixelFormat) {
	format := func(codec *ff.AVCodec) ff.AVPixelFormat {
		return codecFormat(codec, ff.AVHWDeviceType(t), ff.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX)
	}
	if codec := ff.AVCodec_find_decoder(id); codec == nil {
		return nil, ff.AV_PIX_FMT_NONE
	} else if f := format(codec); f != ff.AV_PIX_FMT_NONE {
		return codec, f
	}
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if codec.ID() != id || !ff.AVCodec_is_decoder(codec) {
			continue
		} else if f := format(codec); f != ff.AV_PIX_FMT_NONE {
			return codec, f
		}
	}
	return nil, ff.AV_PIX_FMT_NONE
}

// findCodecs returns the codecs which work with a device
func findCodecs(device *ff.AVBufferRef, t ff.AVHWDeviceType) []Codec {
	var software []ff.AVPixelFormat
	if constraints := ff.AVUtil_hwdevice_get_hwframe_constraints(device); constraints != nil {
		software = constraints.SoftwareFormats()
		ff.AVUtil_hwframe_constraints_free(constraints)
	}

	var result []Codec
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		if codec.Type() != ff.AVMEDIA_TYPE_VIDEO || slices.Contains(skipped, codec.Name()) {
			continue
		}
		method := ff.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX
		if codec.IsEncoder() {
			method = ff.AV_CODEC_HW_CONFIG_METHOD_HW_FRAMES_CTX
		}
		format := codecFormat(codec, t, method)
		if format == ff.AV_PIX_FMT_NONE {
			continue
		}

		// What doesn't work isn't worth logging
		var formats []string
		ff.AVUtil_log_capture_only(ff.AV_LOG_PANIC, func() {
			if codec.IsEncoder() {
				for _, f := range encodeFormats {
					if (len(software) == 0 || slices.Contains(software, f)) && testEncode(device, codec, format, f) == nil {
						formats = append(formats, f.String())
					}
				}
				return
			}
			for _, data := range codecSamples(codec.ID().Name()) {
				if f, err := testDecode(device, codec, format, data); err == nil && !slices.Contains(formats, f.String()) {
					formats = append(formats, f.String())
				}
			}
		})
		if len(formats) > 0 {
			result = append(result, Codec{Name: codec.Name(), Codec: codec.ID().Name(), Encoder: codec.IsEncoder(), Formats: formats})
		}
	}
	return result
}

// codecFormat returns the format of a codec's frames on a type of device, or
// AV_PIX_FMT_NONE when it can't use one
func codecFormat(codec *ff.AVCodec, t ff.AVHWDeviceType, method ff.AVCodecHWConfigMethod) ff.AVPixelFormat {
	for i := 0; ; i++ {
		config := ff.AVCodec_get_hw_config(codec, i)
		if config == nil {
			return ff.AV_PIX_FMT_NONE
		} else if config.DeviceType() == t && config.Methods().Is(method) && config.PixFmt() != ff.AV_PIX_FMT_NONE {
			return config.PixFmt()
		}
	}
}

// codecSamples returns the pictures there are in a codec, the 8-bit one first
func codecSamples(name string) [][]byte {
	var result [][]byte
	for _, name := range []string{name, name + "_10"} {
		if data, err := samples.ReadFile(path.Join("samples", strings.ToLower(name)+".bin")); err == nil {
			result = append(result, data)
		}
	}
	return result
}

// testDecode decodes a picture on a device, and returns the format of its data there
func testDecode(device *ff.AVBufferRef, codec *ff.AVCodec, format ff.AVPixelFormat, data []byte) (ff.AVPixelFormat, error) {
	none := ff.AV_PIX_FMT_NONE
	ctx, packet, frame, free, err := newTest(codec)
	if err != nil {
		return none, err
	}
	defer free()
	if err := ctx.SetHWDeviceContext(device); err != nil {
		return none, err
	} else if err := ctx.SetHWFormat(format, true); err != nil {
		return none, err
	}
	ctx.SetWidth(testSize)
	ctx.SetHeight(testSize)
	if err := ff.AVCodec_open(ctx, codec, nil); err != nil {
		return none, err
	} else if err := ff.AVCodec_packet_from_data(packet, data); err != nil {
		return none, err
	}
	packet.SetPts(0)
	packet.SetFlags(ff.AV_PKT_FLAG_KEY)

	if err := ff.AVCodec_send_packet(ctx, packet); err != nil {
		return none, err
	} else if err := ff.AVCodec_send_packet(ctx, nil); err != nil {
		return none, err
	} else if err := ff.AVCodec_receive_frame(ctx, frame); err != nil {
		return none, err
	}
	pool := ff.AVUtil_hwframe_ctx(frame.HWFramesContext())
	if frame.PixFmt() != format || pool == nil {
		return none, gomedia.ErrNotImplemented.With("decoded in software")
	}
	return pool.SoftwareFormat(), nil
}

// testEncode encodes a picture which is on a device
func testEncode(device *ff.AVBufferRef, codec *ff.AVCodec, format, software ff.AVPixelFormat) error {
	ctx, packet, frame, free, err := newTest(codec)
	if err != nil {
		return err
	}
	defer free()
	pool, err := newPool(device, format, software, ff.AVCOL_RANGE_UNSPECIFIED, testSize, testSize, testFrameCount)
	if err != nil {
		return err
	}
	defer ff.AVUtil_buffer_unref(pool)
	if err := ctx.SetHWDeviceContext(device); err != nil {
		return err
	} else if err := ctx.SetHWFramesContext(pool); err != nil {
		return err
	}
	ctx.SetWidth(testSize)
	ctx.SetHeight(testSize)
	ctx.SetPixFmt(format)
	ctx.SetTimeBase(ff.AVUtil_rational(1, 25))
	ctx.SetFramerate(ff.AVUtil_rational(25, 1))
	if err := ff.AVCodec_open(ctx, codec, nil); err != nil {
		return err
	}

	if err := ff.AVUtil_hwframe_get_buffer(pool, frame); err != nil {
		return err
	}
	frame.SetPts(0)
	if err := ff.AVCodec_send_frame(ctx, frame); err != nil {
		return err
	} else if err := ff.AVCodec_send_frame(ctx, nil); err != nil {
		return err
	}
	if err := ff.AVCodec_receive_packet(ctx, packet); errors.Is(err, syscall.EAGAIN) {
		return io.ErrNoProgress
	} else {
		return err
	}
}

// newTest returns a codec, a packet and a frame, and a function which frees them
func newTest(codec *ff.AVCodec) (*ff.AVCodecContext, *ff.AVPacket, *ff.AVFrame, func(), error) {
	ctx, packet, frame := ff.AVCodec_alloc_context(codec), ff.AVCodec_packet_alloc(), ff.AVUtil_frame_alloc()
	free := func() {
		if frame != nil {
			ff.AVUtil_frame_free(frame)
		}
		if packet != nil {
			ff.AVCodec_packet_free(packet)
		}
		if ctx != nil {
			ff.AVCodec_free_context(ctx)
		}
	}
	if ctx == nil || packet == nil || frame == nil {
		free()
		return nil, nil, nil, nil, gomedia.ErrInternalError.With("no memory for a codec")
	}
	return ctx, packet, frame, free, nil
}
