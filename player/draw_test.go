package player_test

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	player "github.com/mutablelogic/go-media/player"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// The colors of a picture's quarters: top left, top right, bottom left and bottom right
var quarters = [4]color.NRGBA{{200, 40, 30, 255}, {30, 180, 60, 255}, {40, 60, 210, 255}, {210, 200, 190, 255}}

// picture returns a frame of the quarters
func picture(t *testing.T, w, h int) *frame.VideoFrame {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, quarters[y*2/h*2+x*2/w])
		}
	}
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	t.Cleanup(func() { f.Close() })
	require.NoError(t, f.FromImage(img))
	return f
}

// convert returns a frame in another pixel format and color space
func convert(t *testing.T, src *frame.VideoFrame, pixfmt ff.AVPixelFormat, space ff.AVColorSpace, levels ff.AVColorRange) *frame.VideoFrame {
	t.Helper()
	dst, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	t.Cleanup(func() { dst.Close() })
	dst.SetPixFmt(pixfmt)
	dst.SetWidth(src.Width())
	dst.SetHeight(src.Height())
	dst.SetColorspace(space)
	dst.SetColorRange(levels)
	require.NoError(t, dst.AllocateBuffers())
	ctx := ff.SWScale_alloc_context()
	defer ff.SWScale_free_context(ctx)
	require.NoError(t, ff.SWScale_scale_frame(ctx, dst.AVFrame, src.AVFrame, true))
	return dst
}

func draw(t *testing.T, p *player.Player, f *frame.VideoFrame, mirrored bool, angle, w, h int) (at func(x, y float64) color.NRGBA, format string) {
	t.Helper()
	var data []byte
	require.NoError(t, onMain(func() (err error) { data, format, err = p.Draw(f, mirrored, angle, w, h); return err }))
	require.Equal(t, w*h*4, len(data))
	return func(x, y float64) color.NRGBA {
		i := (int(y*float64(h))*w + int(x*float64(w))) * 4
		return color.NRGBA{data[i], data[i+1], data[i+2], data[i+3]}
	}, format
}

func same(t *testing.T, want, got color.NRGBA, delta float64, name string) {
	t.Helper()
	assert.InDeltaSlice(t, []uint8{want.R, want.G, want.B}, []uint8{got.R, got.G, got.B}, delta, name)
}

////////////////////////////////////////////////////////////////////////////////
// TESTS

// Every format has the colors which FFmpeg gives it
func Test_Colors(t *testing.T) {
	p := newPlayer(t)
	const unknown, limited, full = ff.AVCOL_RANGE_UNSPECIFIED, ff.AVCOL_RANGE_MPEG, ff.AVCOL_RANGE_JPEG
	for _, test := range []struct {
		pixfmt ff.AVPixelFormat
		space  ff.AVColorSpace
		levels ff.AVColorRange
		format string
	}{
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_BT709, limited, "IYUV"},
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_BT709, full, "IYUV"},
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_SMPTE170M, limited, "IYUV"},
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_BT470BG, full, "IYUV"},
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_BT2020_NCL, limited, "RGB24"},
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_SMPTE240M, limited, "RGB24"},
		{ff.AV_PIX_FMT_YUV420P, ff.AVCOL_SPC_UNSPECIFIED, unknown, "IYUV"},
		{ff.AV_PIX_FMT_YUVJ420P, ff.AVCOL_SPC_UNSPECIFIED, full, "IYUV"},
		{ff.AV_PIX_FMT_YUVJ444P, ff.AVCOL_SPC_SMPTE170M, full, "IYUV"},
		{ff.AV_PIX_FMT_NV12, ff.AVCOL_SPC_BT709, limited, "NV12"},
		{ff.AV_PIX_FMT_NV21, ff.AVCOL_SPC_BT709, limited, "NV21"},
		{ff.AV_PIX_FMT_YUYV422, ff.AVCOL_SPC_BT709, limited, "YUY2"},
		{ff.AV_PIX_FMT_UYVY422, ff.AVCOL_SPC_SMPTE170M, limited, "UYVY"},
		{ff.AV_PIX_FMT_YUV422P, ff.AVCOL_SPC_BT709, limited, "IYUV"},
		{ff.AV_PIX_FMT_YUV444P, ff.AVCOL_SPC_BT709, limited, "IYUV"},
		{ff.AV_PIX_FMT_YUV420P10LE, ff.AVCOL_SPC_BT709, limited, "IYUV"},
		{ff.AV_PIX_FMT_YUV422P10LE, ff.AVCOL_SPC_BT709, full, "IYUV"},
		{ff.AV_PIX_FMT_P010LE, ff.AVCOL_SPC_BT709, limited, "IYUV"},
		{ff.AV_PIX_FMT_YUVA420P, ff.AVCOL_SPC_SMPTE170M, limited, "ABGR8888"},
		{ff.AV_PIX_FMT_RGB24, ff.AVCOL_SPC_RGB, full, "RGB24"},
		{ff.AV_PIX_FMT_BGR24, ff.AVCOL_SPC_RGB, full, "BGR24"},
		{ff.AV_PIX_FMT_RGBA, ff.AVCOL_SPC_RGB, full, "ABGR8888"},
		{ff.AV_PIX_FMT_BGRA, ff.AVCOL_SPC_RGB, full, "ARGB8888"},
		{ff.AV_PIX_FMT_ARGB, ff.AVCOL_SPC_RGB, full, "BGRA8888"},
		{ff.AV_PIX_FMT_ABGR, ff.AVCOL_SPC_RGB, full, "RGBA8888"},
		{ff.AV_PIX_FMT_GBRP, ff.AVCOL_SPC_RGB, full, "RGB24"},
		{ff.AV_PIX_FMT_GRAY8, ff.AVCOL_SPC_UNSPECIFIED, full, "RGB24"},
		{ff.AV_PIX_FMT_GRAY8, ff.AVCOL_SPC_UNSPECIFIED, limited, "RGB24"},
	} {
		name := ff.AVUtil_get_pix_fmt_name(test.pixfmt) + "/" + ff.AVUtil_color_space_name(test.space) + "/" + ff.AVUtil_color_range_name(test.levels)
		t.Run(name, func(t *testing.T) {
			f := convert(t, picture(t, 64, 48), test.pixfmt, test.space, test.levels)
			at, format := draw(t, p, f, false, 0, 64, 48)
			assert.Equal(t, "SDL_PIXELFORMAT_"+test.format, format)
			img, err := f.Image(frame.WithRGB())
			require.NoError(t, err)
			for i := range 4 {
				x, y := 0.25+float64(i%2)/2, 0.25+float64(i/2)/2
				want := color.NRGBAModel.Convert(img.At(int(x*64), int(y*48))).(color.NRGBA)
				same(t, want, at(x, y), 6, name)
				if test.pixfmt != ff.AV_PIX_FMT_GRAY8 {
					same(t, quarters[i], at(x, y), 8, name)
				}
			}
		})
	}
}

// It's turned, and mirrored before that, and keeps its shape in the window
func Test_Turned(t *testing.T) {
	p := newPlayer(t)
	f := picture(t, 64, 32)
	for _, test := range []struct {
		mirrored bool
		angle    int
		want     [4]int // which quarter is in each
	}{
		{false, 0, [4]int{0, 1, 2, 3}},
		{false, 90, [4]int{2, 0, 3, 1}},
		{false, 180, [4]int{3, 2, 1, 0}},
		{false, 270, [4]int{1, 3, 0, 2}},
		{true, 0, [4]int{1, 0, 3, 2}},
		{true, 90, [4]int{3, 1, 2, 0}},
	} {
		// The window is twice as wide as the picture, which is in the middle
		w, h := 256, 64
		if test.angle%180 != 0 {
			w, h = 64, 64
		}
		at, _ := draw(t, p, f, test.mirrored, test.angle, w, h)
		for i, quarter := range test.want {
			x, y := 0.375+float64(i%2)/4, 0.25+float64(i/2)/2
			same(t, quarters[quarter], at(x, y), 2, "quarter")
			same(t, color.NRGBA{}, at(float64(i%2)*0.98, y), 0, "bar")
		}
	}
}

// The size and format change while it's playing, and each picture fits the same window
func Test_Resized(t *testing.T) {
	p := newPlayer(t)
	var frames []*frame.VideoFrame
	for i, size := range [][2]int{{64, 48}, {320, 180}, {33, 17}, {48, 96}, {64, 48}} {
		for j, pixfmt := range []ff.AVPixelFormat{ff.AV_PIX_FMT_YUV444P, ff.AV_PIX_FMT_YUV420P10LE, ff.AV_PIX_FMT_YUV420P, ff.AV_PIX_FMT_RGB24} {
			space, levels := ff.AVCOL_SPC_BT709, ff.AVCOL_RANGE_MPEG
			if pixfmt == ff.AV_PIX_FMT_RGB24 {
				space, levels = ff.AVCOL_SPC_RGB, ff.AVCOL_RANGE_JPEG
			}
			f := convert(t, picture(t, size[0], size[1]), pixfmt, space, levels)
			f.SetTimeBase(ff.AVUtil_rational(1, 50))
			f.SetPts(int64(i*4 + j))
			f.SetDuration(1)
			frames = append(frames, f)
		}
	}
	require.NoError(t, onMain(func() error {
		return p.Run(t.Context(), func(context.Context) error {
			for _, f := range frames {
				if err := p.Frame(f); err != nil {
					return err
				}
			}
			return nil
		})
	}))
	for _, f := range frames {
		at, _ := draw(t, p, f, false, 0, 200, 200)
		w, h := f.DisplaySize()
		fit := 1 / float64(max(w, h))
		for i := range 4 {
			x, y := 0.5+(float64(i%2)-0.5)*0.5*float64(w)*fit, 0.5+(float64(i/2)-0.5)*0.5*float64(h)*fit
			same(t, quarters[i], at(x, y), 8, f.PixFmt().String())
		}
	}
}

// A picture whose pixels aren't square is as wide as it's displayed
func Test_Anamorphic(t *testing.T) {
	p := newPlayer(t)
	f := picture(t, 32, 32)
	f.SetSampleAspectRatio(ff.AVUtil_rational(2, 1))
	at, _ := draw(t, p, f, false, 0, 64, 64)
	same(t, color.NRGBA{}, at(0.5, 0.1), 0, "bar")
	same(t, quarters[0], at(0.05, 0.4), 2, "edge")
	same(t, quarters[3], at(0.95, 0.6), 2, "edge")
}

// Channels are mixed for the speakers, in every format, and a center isn't lost
func Test_Channels(t *testing.T) {
	p := newPlayer(t)
	_ = p
	for _, format := range []ff.AVSampleFormat{ff.AV_SAMPLE_FMT_FLT, ff.AV_SAMPLE_FMT_FLTP, ff.AV_SAMPLE_FMT_S16, ff.AV_SAMPLE_FMT_S32P} {
		for _, name := range []string{"mono", "stereo", "3.0", "5.0", "5.1", "7.1"} {
			src, err := frame.NewAudioFrame(0)
			require.NoError(t, err)
			samples := make([]float32, 480)
			for i := range samples {
				samples[i] = 0.5
			}
			require.NoError(t, src.FromFloat32(samples, 48000, 1))

			// The same sound in every channel
			f, err := frame.NewAudioFrame(0)
			require.NoError(t, err)
			var layout ff.AVChannelLayout
			require.NoError(t, ff.AVUtil_channel_layout_from_string(&layout, name))
			f.SetSampleFormat(format)
			f.SetSampleRate(48000)
			require.NoError(t, f.SetChannelLayout(layout))
			ctx := ff.SWResample_alloc()
			require.NoError(t, ff.SWResample_convert_frame(ctx, src.AVFrame, f.AVFrame))
			ff.SWResample_free(ctx)

			var data []byte
			var channels int
			require.NoError(t, onMain(func() (err error) { data, channels, err = player.Convert(f); return err }))
			require.Len(t, data, 480*channels*4, name)
			for i := range channels {
				v := math.Float32frombits(binary.NativeEndian.Uint32(data[(240*channels+i)*4:]))
				if name == "mono" || name == "stereo" {
					assert.InDelta(t, 0.5, math.Abs(float64(v)), 0.36, "%s channel %d", name, i)
				} else {
					assert.False(t, math.IsNaN(float64(v)))
				}
			}
			src.Close()
			f.Close()
		}
	}
}
