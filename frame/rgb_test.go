package frame_test

import (
	"image"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// flat returns a frame of a planar format, each of whose planes has one value
func flat(t *testing.T, pixfmt ff.AVPixelFormat, width, height int, values ...uint16) *frame.VideoFrame {
	t.Helper()
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	f.SetPixFmt(pixfmt)
	f.SetWidth(width)
	f.SetHeight(height)
	require.NoError(t, f.AllocateBuffers())
	for plane, value := range values {
		if pixfmt == ff.AV_PIX_FMT_YUV420P10LE {
			data := f.Uint16(plane)
			for i := range data {
				data[i] = value
			}
		} else {
			data := f.Bytes(plane)
			for i := range data {
				data[i] = uint8(value)
			}
		}
	}
	return f
}

// Red, white and black are what they are in each color space and range
func TestImage_RGB(t *testing.T) {
	for _, test := range []struct {
		name    string
		pixfmt  ff.AVPixelFormat
		space   ff.AVColorSpace
		range_  ff.AVColorRange
		yuv     []uint16
		r, g, b int
	}{
		{"red bt709", ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_BT709, ff.AVCOL_RANGE_MPEG, []uint16{63, 102, 240}, 255, 0, 0},
		{"red bt601", ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_SMPTE170M, ff.AVCOL_RANGE_MPEG, []uint16{81, 90, 240}, 255, 0, 0},
		{"red bt601 full", ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_SMPTE170M, ff.AVCOL_RANGE_JPEG, []uint16{76, 85, 255}, 255, 0, 0},
		{"red bt709 10-bit", ff.AV_PIX_FMT_YUV420P10LE, ff.AVCOL_SPC_BT709, ff.AVCOL_RANGE_MPEG, []uint16{250, 409, 960}, 255, 0, 0},
		{"white", ff.AV_PIX_FMT_YUV444P, ff.AVCOL_SPC_BT709, ff.AVCOL_RANGE_MPEG, []uint16{235, 128, 128}, 255, 255, 255},
		{"black", ff.AV_PIX_FMT_YUV422P, ff.AVCOL_SPC_BT709, ff.AVCOL_RANGE_MPEG, []uint16{16, 128, 128}, 0, 0, 0},
		{"white gray", ff.AV_PIX_FMT_GRAY8, ff.AVCOL_SPC_UNSPECIFIED, ff.AVCOL_RANGE_UNSPECIFIED, []uint16{255}, 255, 255, 255},
		{"white limited gray", ff.AV_PIX_FMT_GRAY8, ff.AVCOL_SPC_UNSPECIFIED, ff.AVCOL_RANGE_MPEG, []uint16{235}, 255, 255, 255},
		{"black limited gray", ff.AV_PIX_FMT_GRAY8, ff.AVCOL_SPC_BT709, ff.AVCOL_RANGE_MPEG, []uint16{16}, 0, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := flat(t, test.pixfmt, 64, 48, test.yuv...)
			f.SetColorspace(test.space)
			f.SetColorRange(test.range_)
			f.SetSampleAspectRatio(ff.AVUtil_rational(2, 1))
			for _, size := range []struct {
				opts []frame.ImageOpt
				size image.Point
			}{
				{nil, image.Pt(64, 48)},
				{[]frame.ImageOpt{frame.WithSquarePixels()}, image.Pt(128, 48)},
				{[]frame.ImageOpt{frame.WithImageSize(33, 0)}, image.Pt(33, 12)},
			} {
				img, err := f.Image(append(size.opts, frame.WithRGB())...)
				require.NoError(t, err)
				require.IsType(t, new(frame.RGB24), img)
				assert.Equal(t, size.size, img.Bounds().Size())
				r, g, b, _ := img.At(size.size.X/2, size.size.Y/2).RGBA()
				assert.InDelta(t, test.r, r>>8, 3)
				assert.InDelta(t, test.g, g>>8, 3)
				assert.InDelta(t, test.b, b>>8, 3)
			}
		})
	}
}

// A pixel format which Go doesn't have is converted, and its alpha is kept
func TestImage_Convert(t *testing.T) {
	img, err := flat(t, ff.AV_PIX_FMT_YUV420P10LE, 64, 48, 940, 512, 512).Image()
	require.NoError(t, err)
	assert.IsType(t, new(frame.RGB24), img)
	img, err = flat(t, ff.AV_PIX_FMT_YUVA420P, 64, 48, 235, 128, 128, 100).Image()
	require.NoError(t, err)
	require.IsType(t, new(image.NRGBA), img)
	assert.InDelta(t, 100, img.(*image.NRGBA).NRGBAAt(10, 10).A, 1)

	// One which isn't in memory, or isn't set
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer f.Close()
	_, err = f.Image()
	assert.Error(t, err)
	f.SetPixFmt(ff.AV_PIX_FMT_VIDEOTOOLBOX)
	_, err = f.Image(frame.WithRGB())
	assert.Error(t, err)

	// One without any pixels
	f.SetPixFmt(ff.AV_PIX_FMT_NV12)
	f.SetWidth(64)
	f.SetHeight(48)
	_, err = f.Image()
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)

	// A color space which FFmpeg doesn't convert
	ictcp := flat(t, ff.AV_PIX_FMT_YUV420P10LE, 64, 48, 940, 512, 512)
	ictcp.SetColorspace(ff.AVCOL_SPC_ICTCP)
	_, err = ictcp.Image()
	assert.ErrorContains(t, err, "ictcp")
}

// Each field of an interlaced frame is converted
func TestImage_Interlaced(t *testing.T) {
	f := flat(t, ff.AV_PIX_FMT_YUV420P, 64, 48, 63, 102, 240)
	f.SetColorspace(ff.AVCOL_SPC_BT709)
	f.SetInterlaced(true)
	for _, opts := range [][]frame.ImageOpt{{frame.WithRGB()}, {frame.WithRGB(), frame.WithImageSize(32, 0)}, {frame.WithRGB(), frame.WithImageSize(33, 25)}} {
		img, err := f.Image(opts...)
		require.NoError(t, err)
		for y := range img.Bounds().Dy() {
			r, g, b, _ := img.At(10, y).RGBA()
			assert.InDelta(t, 255, r>>8, 3)
			assert.InDelta(t, 0, g>>8, 3)
			assert.InDelta(t, 0, b>>8, 3)
		}
	}
	assert.True(t, f.IsInterlaced())
}

func TestTime(t *testing.T) {
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer f.Close()
	_, known := f.Time()
	assert.False(t, known)
	f.SetTimeBase(ff.AVUtil_rational(1, 25))
	_, known = f.Time()
	assert.False(t, known)
	f.SetPts(30)
	at, known := f.Time()
	assert.True(t, known)
	assert.Equal(t, 1200*time.Millisecond, at)

	// The decoder's estimate, which is only used without a pts
	f.SetBestEffortTs(50)
	at, _ = f.Time()
	assert.Equal(t, 1200*time.Millisecond, at)
	f.SetPts(int64(ff.AV_NOPTS_VALUE))
	at, _ = f.Time()
	assert.Equal(t, 2*time.Second, at)
}
