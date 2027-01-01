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
}

//////////////////////////////////////////////////////////////////////////////
// GLOBALS

// fixedFrames is the number of frames for a device which can't make more once it has
// started. It's as many as an encoder keeps, with a few to spare.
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
		if needed {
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
	frames := 0
	if device.Type() == hardware.QSV {
		frames = fixedFrames
	}

	var result error
	for _, pixels := range formats {
		pool, err := device.FramesContext(pixels, par.Width(), par.Height(), frames, hardware.WithColorRange(par.ColorRange()))
		if err == nil {
			s := &surfaces{info: device.Info(), pool: pool, format: pixels}
			if err = open(s, format, ref); err == nil {
				return s, nil
			}
			s.Close()
		}
		if result == nil {
			result = err
		}
	}
	return nil, result
}

// Close releases the pool
func (s *surfaces) Close() {
	ff.AVUtil_buffer_unref(s.pool)
	s.pool = nil
}

// accepts returns whether a frame can be encoded as it is, which is when it's on the same
// device, with the same size and format of pixels, and nothing to crop at the left or top
func (s *surfaces) accepts(f *frame.VideoFrame) bool {
	if !f.IsHardware() || f.SoftwareFormat() != s.format {
		return false
	}
	want, have := ff.AVUtil_hwframe_ctx(s.pool), ff.AVUtil_hwframe_ctx(f.HWFramesContext())
	if have.Format() != want.Format() || f.Width() != want.Width() || f.Height() != want.Height() {
		return false
	}
	if left, top, _, _ := f.AVFrame.Crop(); left != 0 || top != 0 {
		return false
	}
	// There's only one of VideoToolbox's, however often it's opened
	return s.info.Type == hardware.VideoToolbox || ff.AVUtil_hwdevice_ctx(have.Device()) == ff.AVUtil_hwdevice_ctx(want.Device())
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
	up, err := f.UploadTo(s.pool)
	if err != nil {
		return err
	}
	return errors.Join(e.encode(ctx, f.Stream(), up.AVFrame), up.Close())
}
