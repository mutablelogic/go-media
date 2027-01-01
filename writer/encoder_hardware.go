package writer

import (
	"errors"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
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

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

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
				s := &surfaces{info: device.Info(), pool: pool, format: pixels, from: from, fixed: frames > 0}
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
