package writer

import (
	"errors"
	"slices"
	"strings"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// TYPES

// surfaces are the frames on a device which a stream's encoder takes
type surfaces struct {
	info   hardware.Info
	pool   *ff.AVBufferRef
	format ff.AVPixelFormat // Of their pixels, such as NV12
	fixed  bool             // The encoder only takes frames which are from the pool

	// For frames in the profile's format, when it's the device's in another order
	from    ff.AVPixelFormat
	par     *ff.AVCodecParameters
	convert *Resampler
}

//////////////////////////////////////////////////////////////////////////////
// GLOBALS

// fixedFrames is the number of frames for QSV when its runtime can't make more as they're
// needed, which is before 2.9. It's as many as an encoder keeps, with a few to spare.
const fixedFrames = 32

// amfSuffix is of the encoders which end the program with a Direct3D 11 frame from
// another pool
const amfSuffix = "_amf"

// losslessFormats are those which FFV1 encodes from a device's frames. Other encoders may
// open with more than 4:2:0, and then fail, or have the wrong pictures, so a profile has to
// set it. RGB is always 10-bit, as ffv1_vulkan has the wrong pictures from BGR0 on Intel's
// GPUs.
var losslessFormats = []ff.AVPixelFormat{
	ff.AV_PIX_FMT_NV12, ff.AV_PIX_FMT_YUV422P, ff.AV_PIX_FMT_YUV444P, ff.AV_PIX_FMT_GBRP10LE,
}

// deepFormats are also FFV1's, if it opens with the last of them. FFmpeg 8.0 can't.
var deepFormats = []ff.AVPixelFormat{
	ff.AV_PIX_FMT_YUV420P10LE, ff.AV_PIX_FMT_YUV422P10LE, ff.AV_PIX_FMT_YUV444P10LE,
}

// deviceFormats are the formats which devices have in place of others with the same pixels
var deviceFormats = map[ff.AVPixelFormat]ff.AVPixelFormat{
	ff.AV_PIX_FMT_YUV420P:     ff.AV_PIX_FMT_NV12,
	ff.AV_PIX_FMT_YUV420P10LE: ff.AV_PIX_FMT_P010LE,
}

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Hardware returns the device whose frames a stream's encoder takes, or false when it takes
// them from memory, as some hardware encoders do, unless they're given a device
func (e *Encoder) Hardware(streamID int) (hardware.Info, bool) {
	e.RLock()
	defer e.RUnlock()
	if s, exists := e.surfaces[streamID]; exists {
		return s.info, true
	}
	return hardware.Info{}, false
}

// Accepts returns whether Encode takes a frame which is on a device as it is, for a
// stream. Others have to be downloaded first.
func (e *Encoder) Accepts(streamID int, f *frame.VideoFrame) bool {
	e.RLock()
	defer e.RUnlock()
	s, exists := e.surfaces[streamID]
	return exists && f != nil && s.accepts(f)
}

// PixelFormats returns the formats of frames in memory which a profile's encoder takes, or
// nil for any. With a device, they're those which it has too. An encoder which only takes
// frames on a device has NV12, and 10 bits when it opens with it. The profile doesn't need a
// size or a frame rate.
func (e *Encoder) PixelFormats(p *profile.VideoProfile) ([]ff.AVPixelFormat, error) {
	if p == nil || p.Codec() == nil || p.Codec().Context() == nil {
		return nil, gomedia.ErrBadParameter.With("profile has no resolved codec")
	}
	codec := p.Codec().Context()
	e.RLock()
	device, closeDevice, err := e.deviceFor(p)
	e.RUnlock()
	if err != nil {
		return nil, err
	}
	defer closeDevice()

	formats := slices.DeleteFunc(slices.Clone(codec.PixelFormats()), ff.AVUtil_pix_fmt_is_hwaccel)
	if surfacesOnly(codec) {
		if device == nil {
			var err error
			if device, err = hardware.DefaultEncoder(codec); err != nil {
				return []ff.AVPixelFormat{ff.AV_PIX_FMT_NV12}, nil
			}
			defer device.Close()
		}
		return surfacePixels(p, device)
	}
	if device == nil || device.Encoder(codec) == ff.AV_PIX_FMT_NONE {
		return formats, nil
	}
	has := device.Formats()
	if len(has) == 0 {
		return formats, nil
	}
	both := slices.DeleteFunc(slices.Clone(formats), func(f ff.AVPixelFormat) bool {
		if f == ff.AV_PIX_FMT_BGRA && codec.ID().Name() == "mjpeg" {
			return true // mjpeg_qsv has no pictures with these on a device
		}
		other, exists := deviceFormats[f]
		return !slices.Contains(has, f) && !(exists && slices.Contains(has, other))
	})
	if len(both) == 0 {
		return formats, nil
	}
	return both, nil
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// surfacePixels returns the formats for an encoder which only takes frames on a device, as
// FFmpeg doesn't say: NV12, and P010LE if it opens with it, as not every encoder can. FFV1
// has more, as it's lossless.
func surfacePixels(p *profile.VideoProfile, device *hardware.Device) ([]ff.AVPixelFormat, error) {
	has := device.Formats()
	formats, deep := []ff.AVPixelFormat{ff.AV_PIX_FMT_NV12}, []ff.AVPixelFormat{ff.AV_PIX_FMT_P010LE}
	if p.Codec().Context().ID().Name() == "ffv1" {
		formats, deep = slices.Clone(losslessFormats), slices.Clone(deepFormats)
	}
	missing := func(f ff.AVPixelFormat) bool {
		return f != ff.AV_PIX_FMT_NV12 && !slices.Contains(has, f)
	}
	formats, deep = slices.DeleteFunc(formats, missing), slices.DeleteFunc(deep, missing)
	if len(deep) == 0 {
		return formats, nil
	}
	try, err := p.Clone()
	if err != nil {
		return nil, err
	}
	for _, option := range []struct {
		name  string
		value any
		set   bool
	}{
		{profile.OptionWidth, 256, p.Width != nil},
		{profile.OptionHeight, 256, p.Height != nil},
		{profile.OptionFrameRate, 25.0, p.FrameRate != nil},
		{profile.OptionPixelFormat, deep[len(deep)-1].String(), false},
	} {
		if !option.set {
			if err := try.Set(option.name, option.value); err != nil {
				return nil, err
			}
		}
	}
	e, err := NewEncoder(func(*ff.AVPacket) error { return nil })
	if err != nil {
		return nil, err
	}
	defer e.Close()
	e.SetHardware(device)

	// It isn't worth logging when it doesn't
	ff.AVUtil_log_capture_only(ff.AV_LOG_PANIC, func() {
		if e.CheckEncoder(try) == nil {
			formats = append(formats, deep...)
		}
	})
	return formats, nil
}

// surfacesOnly returns whether an encoder only takes frames which are on a device
func surfacesOnly(codec *ff.AVCodec) bool {
	formats := codec.PixelFormats()
	return len(formats) > 0 && !slices.ContainsFunc(formats, func(f ff.AVPixelFormat) bool {
		return !ff.AVUtil_pix_fmt_is_hwaccel(f)
	})
}

// openSurfaces opens an encoder with a pool of frames on a device, which is the one given,
// or the default one for the encoder when it needs one. It returns nil when it's to take
// them from memory instead. The function opens the encoder's codec, and is called again
// when the device or encoder doesn't have a format.
func openSurfaces(codec *ff.AVCodec, par *ff.AVCodecParameters, device *hardware.Device, open func(*surfaces, ff.AVPixelFormat, *ff.AVBufferRef) error) (*surfaces, error) {
	needed := surfacesOnly(codec) || ff.AVUtil_pix_fmt_is_hwaccel(par.PixelFormat())
	if device == nil && needed {
		var err error
		if device, err = hardware.DefaultEncoder(codec); err != nil {
			return nil, err
		}
		defer device.Close() // The pool keeps it open
	}
	if device == nil {
		return nil, nil
	}
	format := device.Encoder(codec)
	if format == ff.AV_PIX_FMT_NONE {
		if needed || ff.AVCodec_get_hw_config(codec, 0) != nil { // It's for another type of device
			return nil, gomedia.ErrBadParameter.Withf("%v doesn't encode frames which are on %v", codec.Name(), device.Type())
		}
		return nil, nil
	}
	ref := device.Context()
	if ref == nil {
		return nil, gomedia.ErrBadParameter.With("the device is closed")
	}
	defer ff.AVUtil_buffer_unref(ref)

	// Devices and their encoders take NV12 more often than YUV420P
	pixels := par.PixelFormat()
	if pixels == ff.AV_PIX_FMT_NONE || ff.AVUtil_pix_fmt_is_hwaccel(pixels) {
		pixels = ff.AV_PIX_FMT_NV12
	}
	formats := []ff.AVPixelFormat{pixels}
	if other, exists := deviceFormats[pixels]; exists {
		formats = []ff.AVPixelFormat{other, pixels}
	}
	sizes := []int{0}
	if device.Type() == hardware.QSV {
		sizes = []int{0, fixedFrames}
	}

	var failed []error
	from := pixels
	for _, frames := range sizes {
		for _, pixels := range formats {
			pool, err := device.FramesContext(pixels, par.Width(), par.Height(), frames, hardware.WithColorRange(par.ColorRange()))
			if err == nil {
				s := &surfaces{info: device.Info(), pool: pool, format: pixels, from: from, fixed: frames > 0 || strings.HasSuffix(codec.Name(), amfSuffix)}
				if err = open(s, format, ref); err == nil {
					return s, nil
				}
				s.Close()
			}
			if !slices.ContainsFunc(failed, func(e error) bool { return e.Error() == err.Error() }) {
				failed = append(failed, err)
			}
		}
	}
	return nil, errors.Join(failed...)
}

// Close releases the pool
func (s *surfaces) Close() {
	if s.convert != nil {
		s.convert.Close()
		ff.AVCodec_parameters_free(s.par)
		s.convert, s.par = nil, nil
	}
	ff.AVUtil_buffer_unref(s.pool)
	s.pool = nil
}

// accepts returns whether a frame can be encoded as it is, which is when it's on the same
// device, with the same size and format of pixels, and nothing to crop
func (s *surfaces) accepts(f *frame.VideoFrame) bool {
	if !f.IsHardware() || f.SoftwareFormat() != s.format {
		return false
	}
	want, have := ff.AVUtil_hwframe_ctx(s.pool), ff.AVUtil_hwframe_ctx(f.HWFramesContext())
	if s.fixed && have != want {
		return false
	}
	if have.Format() != want.Format() || f.Width() != want.Width() || f.Height() != want.Height() {
		return false
	}
	if left, top, right, bottom := f.AVFrame.Crop(); left != 0 || top != 0 || right != 0 || bottom != 0 {
		return false
	}
	// There's only one of VideoToolbox's, however often it's opened. Its frames are limited
	// unless their pool is full range.
	if s.info.Type == hardware.VideoToolbox {
		return (have.ColorRange() == ff.AVCOL_RANGE_JPEG) == (want.ColorRange() == ff.AVCOL_RANGE_JPEG)
	}
	return ff.AVUtil_hwdevice_ctx(have.Device()) == ff.AVUtil_hwdevice_ctx(want.Device())
}

// encodeSurface encodes a frame which is on the device, or is copied to it
func (e *Encoder) encodeSurface(ctx *ff.AVCodecContext, s *surfaces, f *frame.VideoFrame) error {
	if s.accepts(f) {
		return e.encode(ctx, f.Stream(), f.AVFrame)
	} else if f.IsHardware() {
		return gomedia.ErrBadParameter.Withf("the encoder can't take the frame, which is %dx%d %v on %v: download it first", f.Width(), f.Height(), f.SoftwareFormat(), f.HardwareType())
	}
	pool := ff.AVUtil_hwframe_ctx(s.pool)
	if f.Width() != pool.Width() || f.Height() != pool.Height() {
		return gomedia.ErrBadParameter.Withf("the frame is %dx%d, and the encoder's are %dx%d", f.Width(), f.Height(), pool.Width(), pool.Height())
	}
	if f.PixFmt() == s.from && s.from != s.format {
		return s.reorder(f, func(f *frame.VideoFrame) error {
			return e.encodeSurface(ctx, s, f)
		})
	}
	up, err := f.UploadTo(s.pool)
	if err != nil {
		return err
	}
	return errors.Join(e.encode(ctx, f.Stream(), up.AVFrame), up.Close())
}

// reorder converts a frame to the format of the device's, such as from YUV420P to NV12,
// which has the same samples, and passes it to a function with the same timestamp. Its
// range is only converted when the device's frames have one of their own.
func (s *surfaces) reorder(f *frame.VideoFrame, fn func(*frame.VideoFrame) error) error {
	if s.convert == nil {
		par := ff.AVCodec_parameters_alloc()
		if par == nil {
			return gomedia.ErrInternalError.With("failed to allocate codec parameters")
		}
		par.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
		par.SetPixelFormat(s.format)
		par.SetWidth(f.Width())
		par.SetHeight(f.Height())
		// The timestamps are the frame's, whose time base may not be set
		convert, err := NewResampler(par, 0, ff.AVUtil_rational(1, ff.AV_TIME_BASE))
		if err != nil {
			ff.AVCodec_parameters_free(par)
			return err
		}
		s.par, s.convert = par, convert
	}
	color := ff.AVUtil_hwframe_ctx(s.pool).ColorRange()
	if color == ff.AVCOL_RANGE_UNSPECIFIED {
		color = f.ColorRange()
	}
	s.par.SetColorRange(color)
	return s.convert.Process(f, func(converted frame.Frame) error {
		v := converted.(*frame.VideoFrame)
		v.SetPts(f.Pts())
		v.SetTimeBase(f.TimeBase())
		return fn(v)
	})
}
