package frame_test

import (
	"errors"
	"image"
	"testing"
	"unsafe"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// eachDevice runs a test with each device there is here which FFmpeg can make frames for
func eachDevice(t *testing.T, fn func(*testing.T, *hardware.Device)) {
	t.Helper()
	devices := hardware.Devices()
	if len(devices) == 0 {
		t.Skip("there's no device here")
	}
	for _, info := range devices {
		t.Run(info.Type.String()+info.Device, func(t *testing.T) {
			device, err := hardware.Open(info.Type, info.Device)
			require.NoError(t, err)
			defer device.Close()
			pool, err := device.FramesContext(ff.AV_PIX_FMT_NV12, 320, 240, 1)
			if errors.Is(err, gomedia.ErrNotImplemented) {
				t.Skip(err)
			}
			require.NoError(t, err)
			ff.AVUtil_buffer_unref(pool)
			fn(t, device)
		})
	}
}

// pattern returns a frame whose samples each depend on where they are
func pattern(t *testing.T, format ff.AVPixelFormat, width, height int) *frame.VideoFrame {
	t.Helper()
	f, err := frame.NewVideoFrame(3)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	f.SetPixFmt(format)
	f.SetWidth(width)
	f.SetHeight(height)
	f.SetPts(42)
	f.SetTimeBase(ff.AVUtil_rational(1, 25))
	f.SetSampleAspectRatio(ff.AVUtil_rational(4, 3))
	f.SetColorspace(ff.AVCOL_SPC_BT709)
	f.SetColorRange(ff.AVCOL_RANGE_MPEG)
	require.NoError(t, f.AllocateBuffers())
	for plane := range ff.AVUtil_pix_fmt_count_planes(format) {
		data, stride := f.Bytes(plane), f.Linesize(plane)
		for i := range data {
			data[i] = uint8(16 + (i%stride*3+i/stride*7+plane*50)%200)
		}
	}
	return f
}

// assertPixels checks that two frames have the same pixels, whatever their strides
func assertPixels(t *testing.T, want, got *frame.VideoFrame) {
	t.Helper()
	require.Equal(t, want.PixFmt(), got.PixFmt())
	require.Equal(t, want.Width(), got.Width())
	require.Equal(t, want.Height(), got.Height())
	// NV12's and YUV420P's rows are as wide as the picture, or half of it
	for plane := range ff.AVUtil_pix_fmt_count_planes(want.PixFmt()) {
		width := want.Width()
		if plane > 0 && want.PixFmt() == ff.AV_PIX_FMT_YUV420P {
			width /= 2
		}
		a, b := want.Bytes(plane), got.Bytes(plane)
		require.NotEmpty(t, b)
		for y := range len(a) / want.Linesize(plane) {
			require.Equal(t, a[y*want.Linesize(plane):][:width], b[y*got.Linesize(plane):][:width], "plane %d, row %d", plane, y)
		}
	}
}

func TestHardware_Memory(t *testing.T) {
	f := pattern(t, ff.AV_PIX_FMT_YUV420P, 64, 32)
	assert.False(t, f.IsHardware())
	assert.Equal(t, "none", f.HardwareType().String())
	assert.Equal(t, ff.AV_PIX_FMT_YUV420P, f.SoftwareFormat())

	// It's another reference to the pixels, which are there when this one is closed
	for _, download := range []func() (*frame.VideoFrame, error){
		f.Download,
		func() (*frame.VideoFrame, error) { return f.DownloadAs(ff.AV_PIX_FMT_YUV420P) },
	} {
		got, err := download()
		require.NoError(t, err)
		assertPixels(t, f, got)
		assert.Equal(t, 3, got.Stream())
		assert.Equal(t, int64(42), got.Pts())
		require.NoError(t, got.Close())
	}
	_, err := f.DownloadAs(ff.AV_PIX_FMT_NV12)
	assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	_, err = f.DownloadAs(ff.AV_PIX_FMT_NONE)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = f.Upload(nil)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = f.UploadTo(nil)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)

	empty, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	_, err = empty.Download()
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	require.NoError(t, empty.Close())
	assert.False(t, empty.IsHardware(), "closed")
	assert.Equal(t, ff.AV_PIX_FMT_NONE, empty.SoftwareFormat())
	_, err = empty.Download()
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}

func TestHardware_Upload(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		src := pattern(t, ff.AV_PIX_FMT_NV12, 320, 240)
		up, err := src.Upload(device)
		require.NoError(t, err)
		defer up.Close()
		assert.True(t, up.IsHardware())
		assert.Equal(t, device.Type(), up.HardwareType())
		assert.Equal(t, ff.AV_PIX_FMT_NV12, up.SoftwareFormat())
		assert.NotEqual(t, ff.AV_PIX_FMT_NV12, up.PixFmt())
		assert.Empty(t, up.Bytes(0))
		_, err = up.Upload(device)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)

		// The frame keeps the device open
		require.NoError(t, device.Close())
		_, err = src.Upload(device)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)
		down, err := up.Download()
		require.NoError(t, err)
		defer down.Close()
		assertPixels(t, src, down)
		for _, f := range []*frame.VideoFrame{up, down} {
			assert.Equal(t, 3, f.Stream())
			assert.Equal(t, int64(42), f.Pts())
			assert.Equal(t, ff.AVUtil_rational(1, 25), f.TimeBase())
			assert.Equal(t, ff.AVUtil_rational(4, 3), f.SampleAspectRatio())
			assert.Equal(t, ff.AVCOL_SPC_BT709, f.Colorspace())
			assert.Equal(t, ff.AVCOL_RANGE_MPEG, f.ColorRange())
		}
		as, err := up.DownloadAs(ff.AV_PIX_FMT_NV12)
		require.NoError(t, err)
		assertPixels(t, src, as)
		require.NoError(t, as.Close())
		_, err = up.DownloadAs(ff.AV_PIX_FMT_PAL8)
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	})
}

// One pool has frames for more than one picture, which may be smaller than it
func TestHardware_UploadTo(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		_, err := device.FramesContext(ff.AV_PIX_FMT_PAL8, 320, 240, 2)
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
		_, err = device.FramesContext(ff.AV_PIX_FMT_NV12, 0, 240, 2)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)

		pool, err := device.FramesContext(ff.AV_PIX_FMT_NV12, 320, 240, 2)
		require.NoError(t, err)
		defer ff.AVUtil_buffer_unref(pool)
		for _, size := range [][2]int{{320, 240}, {256, 128}, {320, 240}} {
			src := pattern(t, ff.AV_PIX_FMT_NV12, size[0], size[1])
			up, err := src.UploadTo(pool)
			require.NoError(t, err)
			down, err := up.Download()
			require.NoError(t, err)
			assertPixels(t, src, down)
			require.NoError(t, up.Close())
			require.NoError(t, down.Close())
		}
		_, err = pattern(t, ff.AV_PIX_FMT_NV12, 640, 240).UploadTo(pool)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)
		_, err = pattern(t, ff.AV_PIX_FMT_RGB24, 320, 240).UploadTo(pool)
		assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	})
}

// What a decoder couldn't crop is cropped once the frame is in memory
func TestHardware_Crop(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		src := pattern(t, ff.AV_PIX_FMT_NV12, 320, 240)
		up, err := src.Upload(device)
		require.NoError(t, err)
		defer up.Close()
		up.SetCrop(8, 4, 16, 2)
		down, err := up.Download()
		require.NoError(t, err)
		defer down.Close()
		assert.Equal(t, 320-24, down.Width())
		assert.Equal(t, 240-6, down.Height())
		assert.Equal(t, src.Bytes(0)[4*src.Linesize(0)+8:][:296], down.Bytes(0)[:296])
		assert.Equal(t, src.Bytes(1)[2*src.Linesize(1)+8:][:296], down.Bytes(1)[:296])
		left, top, right, bottom := down.Crop()
		assert.Equal(t, [4]int{}, [4]int{left, top, right, bottom})
	})
}

// An image of a frame on a device is that of the same frame in memory
func TestHardware_Image(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		for _, format := range []ff.AVPixelFormat{ff.AV_PIX_FMT_NV12, ff.AV_PIX_FMT_YUV420P} {
			src := pattern(t, format, 320, 240)
			up, err := src.Upload(device)
			if format != ff.AV_PIX_FMT_NV12 && err != nil {
				require.ErrorIs(t, err, gomedia.ErrNotImplemented)
				continue
			}
			require.NoError(t, err)
			var images []image.Image
			for _, opts := range [][]frame.ImageOpt{nil, {frame.WithRGB()}, {frame.WithSquarePixels()}, {frame.WithRGB(), frame.WithImageSize(100, 0)}} {
				img, err := up.Image(opts...)
				require.NoError(t, err)
				images = append(images, img)
			}
			require.NoError(t, up.Close())
			for i, opts := range [][]frame.ImageOpt{nil, {frame.WithRGB()}, {frame.WithSquarePixels()}, {frame.WithRGB(), frame.WithImageSize(100, 0)}} {
				want, err := src.Image(opts...)
				require.NoError(t, err)
				assert.IsType(t, want, images[i])
				assertSame(t, want, images[i])
			}
		}
	})
}

// What's left of a cropped frame has buffers of its own, which its rows and planes fit in
func TestHardware_Crop_Buffers(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		src := pattern(t, ff.AV_PIX_FMT_NV12, 320, 240)
		up, err := src.Upload(device)
		require.NoError(t, err)
		defer up.Close()
		up.SetCrop(202, 102, 0, 0)
		down, err := up.Download()
		require.NoError(t, err)
		defer down.Close()
		require.Equal(t, 118, down.Width())
		require.Equal(t, 138, down.Height())
		assert.Equal(t, int64(42), down.Pts())
		assert.Equal(t, ff.AVCOL_SPC_BT709, down.Colorspace())
		assert.Less(t, down.Linesize(0), src.Linesize(0))
		for plane, rows := range []int{138, 69} {
			data := down.Bytes(plane)
			require.GreaterOrEqual(t, len(data), (rows-1)*down.Linesize(plane)+118)
			assert.Zero(t, uintptr(unsafe.Pointer(&data[0]))%16, "aligned")
			for y := range rows {
				from := (y+102/(plane+1))*src.Linesize(plane) + 202
				require.Equal(t, src.Bytes(plane)[from:][:118], data[y*down.Linesize(plane):][:118], "plane %d, row %d", plane, y)
			}
		}
	})
}

// A device whose frames have a range as part of their format has that of the picture
func TestHardware_ColorRange(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		for _, color := range []ff.AVColorRange{ff.AVCOL_RANGE_MPEG, ff.AVCOL_RANGE_JPEG} {
			src := pattern(t, ff.AV_PIX_FMT_NV12, 320, 240)
			src.SetColorRange(color)
			one, err := src.Upload(device)
			require.NoError(t, err)
			assert.Equal(t, color, one.ColorRange())
			if device.Type() == hardware.VideoToolbox {
				assert.Equal(t, color, ff.AVUtil_hwframe_ctx(one.HWFramesContext()).ColorRange())
			}
			require.NoError(t, one.Close())

			// Two are used at once, which is the most for some devices
			frames, err := device.FramesContext(ff.AV_PIX_FMT_NV12, 320, 240, 2, hardware.WithColorRange(color))
			require.NoError(t, err)
			defer ff.AVUtil_buffer_unref(frames)
			up, err := src.UploadTo(frames)
			require.NoError(t, err)
			defer up.Close()
			pool := ff.AVUtil_hwframe_ctx(frames)
			if device.Type() == hardware.VideoToolbox {
				assert.Equal(t, color, pool.ColorRange())
			} else {
				assert.Equal(t, ff.AVCOL_RANGE_UNSPECIFIED, pool.ColorRange())
			}
			down, err := up.Download()
			require.NoError(t, err)
			defer down.Close()
			assertPixels(t, src, down)
			assert.Equal(t, color, down.ColorRange())

			// A frame with no range goes to any, and the other range only where each has its own
			src.SetColorRange(ff.AVCOL_RANGE_UNSPECIFIED)
			again, err := src.UploadTo(frames)
			require.NoError(t, err)
			assert.Equal(t, pool.ColorRange(), again.ColorRange())
			require.NoError(t, again.Close())
			src.SetColorRange(ff.AVCOL_RANGE_MPEG + ff.AVCOL_RANGE_JPEG - color)
			if again, err = src.UploadTo(frames); device.Type() == hardware.VideoToolbox {
				assert.ErrorIs(t, err, gomedia.ErrBadParameter)
			} else if assert.NoError(t, err) {
				require.NoError(t, again.Close())
			}
		}
	})
}

// FFmpeg's filter vflip gives frames whose rows go up in memory. Graphs turn them over, but
// one which uses the bindings has them.
func TestHardware_Flipped(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		src, want := pattern(t, ff.AV_PIX_FMT_NV12, 320, 240), pattern(t, ff.AV_PIX_FMT_NV12, 320, 240)
		// These are an AVFrame's first fields
		fields := (*struct {
			data     [8]unsafe.Pointer
			linesize [8]int32
		})(unsafe.Pointer(src.AVFrame))
		for plane, rows := range []int{240, 120} {
			stride := src.Linesize(plane)
			for y := range rows {
				copy(want.Bytes(plane)[y*stride:][:320], src.Bytes(plane)[(rows-1-y)*stride:][:320])
			}
			fields.data[plane] = unsafe.Add(fields.data[plane], (rows-1)*stride)
			fields.linesize[plane] = int32(-stride)
		}
		require.Negative(t, src.Linesize(0))

		up, err := src.Upload(device)
		require.NoError(t, err)
		defer up.Close()
		down, err := up.Download()
		require.NoError(t, err)
		defer down.Close()
		assertPixels(t, want, down)
	})
}
