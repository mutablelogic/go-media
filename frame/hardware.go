package frame

import (
	"errors"
	"slices"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

//////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// IsHardware returns whether the frame's pixels are on a device, such as a GPU,
// rather than in memory. Its PixFmt is then the device's, such as "cuda", and
// its planes are empty.
func (f *VideoFrame) IsHardware() bool {
	return f.AVFrame != nil && ff.AVUtil_pix_fmt_is_hwaccel(f.PixFmt())
}

// HardwareType returns the type of device the frame is on, or zero, which is
// "none", when it's in memory
func (f *VideoFrame) HardwareType() hardware.Type {
	if pool := f.pool(); pool != nil {
		return hardware.Type(ff.AVUtil_hwdevice_ctx(pool.Device()).Type())
	}
	return hardware.Type(ff.AV_HWDEVICE_TYPE_NONE)
}

// SoftwareFormat returns the format of the frame's pixels, wherever they are. It's
// AV_PIX_FMT_NONE when there are none, or it isn't known.
func (f *VideoFrame) SoftwareFormat() ff.AVPixelFormat {
	if f.AVFrame == nil {
		return ff.AV_PIX_FMT_NONE
	} else if !f.IsHardware() {
		return f.PixFmt()
	} else if pool := f.pool(); pool != nil {
		return pool.SoftwareFormat()
	}
	return ff.AV_PIX_FMT_NONE
}

// Download returns a copy of the frame in memory, from the device it's on, in its
// SoftwareFormat, or the nearest to it which the device can copy to. The caller
// closes it. For a frame which is in memory already, it shares the pixels.
func (f *VideoFrame) Download() (*VideoFrame, error) {
	return f.download(ff.AV_PIX_FMT_NONE)
}

// DownloadAs is Download to a format, which is one of those the device can copy
// to. There's often only the SoftwareFormat.
func (f *VideoFrame) DownloadAs(format ff.AVPixelFormat) (*VideoFrame, error) {
	if format == ff.AV_PIX_FMT_NONE {
		return nil, gomedia.ErrBadParameter.With("missing pixel format")
	}
	return f.download(format)
}

// Upload returns a copy of the frame on a device, for an encoder or a filter which
// takes them. The device has to have frames of its pixel format, which is often only
// NV12, or P010LE for 10-bit. The caller closes it.
//
// It makes a pool for the one frame: for more, make one with the device's
// FramesContext, and use UploadTo.
func (f *VideoFrame) Upload(device *hardware.Device) (*VideoFrame, error) {
	if device == nil {
		return nil, gomedia.ErrBadParameter.With("missing device")
	} else if err := f.uploadable(); err != nil {
		return nil, err
	}
	frames, err := device.FramesContext(f.PixFmt(), f.Width(), f.Height(), 1, hardware.WithColorRange(f.ColorRange()))
	if err != nil {
		return nil, err
	}
	defer ff.AVUtil_buffer_unref(frames)
	return f.UploadTo(frames)
}

// UploadTo returns a copy of the frame on a device, in a frame from a pool there. The
// pool is from a device's FramesContext, or is that of a codec, a filter or another
// frame, and its frames are at least as large as this one. The caller closes the copy.
func (f *VideoFrame) UploadTo(frames *ff.AVBufferRef) (*VideoFrame, error) {
	pool := ff.AVUtil_hwframe_ctx(frames)
	if pool == nil {
		return nil, gomedia.ErrBadParameter.With("missing frames")
	} else if err := f.uploadable(); err != nil {
		return nil, err
	} else if f.Width() > pool.Width() || f.Height() > pool.Height() {
		return nil, gomedia.ErrBadParameter.Withf("the frame is %dx%d, which is larger than the device's %dx%d", f.Width(), f.Height(), pool.Width(), pool.Height())
	}
	if want, color := pool.ColorRange(), f.ColorRange(); want != ff.AVCOL_RANGE_UNSPECIFIED && color != ff.AVCOL_RANGE_UNSPECIFIED && color != want {
		return nil, gomedia.ErrBadParameter.Withf("the frame's color range is %v, and the device's frames are %v", color, want)
	}
	formats, err := ff.AVUtil_hwframe_transfer_get_formats(frames, ff.AV_HWFRAME_TRANSFER_DIRECTION_TO)
	if err != nil {
		return nil, err
	} else if !slices.Contains(formats, f.PixFmt()) {
		return nil, gomedia.ErrNotImplemented.Withf("can't copy %v to the device, only %v", f.PixFmt(), formats)
	}

	dst, err := NewVideoFrame(f.Stream())
	if err != nil {
		return nil, err
	}
	if err := ff.AVUtil_hwframe_get_buffer(frames, dst.AVFrame); err != nil {
		dst.Close()
		return nil, err
	}

	// FFmpeg needs the buffers of both to be the same size, and some devices need the rows
	// to go down, which they don't after the filter vflip
	src := f
	if f.Width() != pool.Width() || f.Height() != pool.Height() || f.flipped() {
		if src, err = f.pad(pool.Width(), pool.Height()); err != nil {
			dst.Close()
			return nil, err
		}
		defer src.Close()
	}

	// The colors are copied first, as some devices keep them with the pixels
	if err := errors.Join(ff.AVUtil_frame_copy_props(dst.AVFrame, f.AVFrame), ff.AVUtil_hwframe_transfer_data(dst.AVFrame, src.AVFrame)); err != nil {
		dst.Close()
		return nil, err
	}
	dst.SetWidth(f.Width())
	dst.SetHeight(f.Height())
	if color := pool.ColorRange(); color != ff.AVCOL_RANGE_UNSPECIFIED {
		dst.SetColorRange(color) // The frame may not have said
	}
	return dst, nil
}

//////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// flipped returns whether the rows of any plane go up in memory
func (f *VideoFrame) flipped() bool {
	for plane := range ff.AVUtil_pix_fmt_count_planes(f.PixFmt()) {
		if f.Linesize(plane) < 0 {
			return true
		}
	}
	return false
}

// pad returns a copy of a frame in memory whose buffers are of another size, which is as
// large or larger, with the picture at the top left
func (f *VideoFrame) pad(width, height int) (*VideoFrame, error) {
	dst, err := NewVideoFrame(f.Stream())
	if err != nil {
		return nil, err
	}
	dst.SetPixFmt(f.PixFmt())
	dst.SetWidth(width)
	dst.SetHeight(height)
	if err := dst.AllocateBuffers(); err != nil {
		dst.Close()
		return nil, err
	}
	for plane := range ff.AVUtil_pix_fmt_count_planes(f.PixFmt()) {
		clear(dst.Bytes(plane))
	}
	dst.SetWidth(f.Width())
	dst.SetHeight(f.Height())
	if err := errors.Join(ff.AVUtil_frame_copy(dst.AVFrame, f.AVFrame), ff.AVUtil_frame_copy_props(dst.AVFrame, f.AVFrame)); err != nil {
		dst.Close()
		return nil, err
	}
	dst.SetWidth(width)
	dst.SetHeight(height)
	return dst, nil
}

// pool returns the frames which a frame on a device is from, or nil
func (f *VideoFrame) pool() *ff.AVHWFramesContext {
	if !f.IsHardware() {
		return nil
	}
	return ff.AVUtil_hwframe_ctx(f.HWFramesContext())
}

// uploadable returns an error when the frame has no pixels in memory
func (f *VideoFrame) uploadable() error {
	if f.IsHardware() {
		return gomedia.ErrBadParameter.Withf("the frame is on a device already: %v", f.PixFmt())
	} else if f.AVFrame == nil || !ff.AVUtil_frame_is_allocated(f.AVFrame) {
		return gomedia.ErrBadParameter.With("frame has no pixels")
	}
	return nil
}

// download returns a copy in memory, in a format, or the best there is for
// AV_PIX_FMT_NONE
func (f *VideoFrame) download(format ff.AVPixelFormat) (*VideoFrame, error) {
	if !f.IsHardware() {
		if err := f.uploadable(); err != nil {
			return nil, err
		} else if format != ff.AV_PIX_FMT_NONE && format != f.PixFmt() {
			return nil, gomedia.ErrNotImplemented.Withf("the frame is in memory as %v, not %v", f.PixFmt(), format)
		}
		dst, err := NewVideoFrame(f.Stream())
		if err != nil {
			return nil, err
		}
		if err := ff.AVUtil_frame_ref(dst.AVFrame, f.AVFrame); err != nil {
			dst.Close()
			return nil, err
		}
		return dst, nil
	}

	// Without a format, FFmpeg uses the first, which may not be that of the pixels
	if f.pool() == nil {
		return nil, gomedia.ErrNotImplemented.Withf("can't copy %v from a device which isn't known", f.PixFmt())
	}
	formats, err := ff.AVUtil_hwframe_transfer_get_formats(f.HWFramesContext(), ff.AV_HWFRAME_TRANSFER_DIRECTION_FROM)
	if err != nil {
		return nil, err
	}
	if format == ff.AV_PIX_FMT_NONE {
		if format = f.SoftwareFormat(); !slices.Contains(formats, format) && len(formats) > 0 {
			format = formats[0]
		}
	}
	if !slices.Contains(formats, format) {
		return nil, gomedia.ErrNotImplemented.Withf("can't copy %v from the device, only %v", format, formats)
	}

	dst, err := NewVideoFrame(f.Stream())
	if err != nil {
		return nil, err
	}
	// FFmpeg makes the frame's buffers, and clears the rest of it
	dst.SetPixFmt(format)
	if err := errors.Join(ff.AVUtil_hwframe_transfer_data(dst.AVFrame, f.AVFrame), ff.AVUtil_frame_copy_props(dst.AVFrame, f.AVFrame)); err != nil {
		dst.Close()
		return nil, err
	}

	// A decoder can't take the left and top off a frame which is on a device. What's left
	// then starts inside the buffers, so it's copied to others.
	left, top, _, _ := dst.AVFrame.Crop()
	if err := ff.AVUtil_frame_apply_cropping(dst.AVFrame); err != nil {
		dst.Close()
		return nil, err
	} else if left == 0 && top == 0 {
		return dst, nil
	}
	defer dst.Close()
	return dst.pad(dst.Width(), dst.Height())
}
