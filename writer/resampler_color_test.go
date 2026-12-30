package writer

import (
	"image"
	"image/color"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const (
	bt601   = ff.AVCOL_SPC_SMPTE170M
	bt470bg = ff.AVCOL_SPC_BT470BG
	bt709   = ff.AVCOL_SPC_BT709
	noSpace = ff.AVCOL_SPC_UNSPECIFIED
	limited = ff.AVCOL_RANGE_MPEG
	full    = ff.AVCOL_RANGE_JPEG
	noRange = ff.AVCOL_RANGE_UNSPECIFIED
)

// Every sample of a frame is converted from its color space and range to the
// target's. The samples are pure red, or white for gray.
func TestVideoRescaler_Color(t *testing.T) {
	type side struct {
		pixfmt string
		space  ff.AVColorSpace
		levels ff.AVColorRange
		values []uint8
	}
	red601, red709, red601Full := []uint8{81, 90, 240}, []uint8{63, 102, 240}, []uint8{76, 85, 255}
	for _, test := range []struct {
		name     string
		src, dst side
	}{
		{"bt709 to rgb", side{"yuv420p", bt709, limited, red709}, side{"rgb24", noSpace, noRange, []uint8{255, 0, 0}}},
		{"bt601 to rgb", side{"yuv420p", bt601, limited, red601}, side{"rgb24", noSpace, noRange, []uint8{255, 0, 0}}},
		{"unknown to rgb", side{"yuv420p", noSpace, noRange, red601}, side{"rgb24", noSpace, noRange, []uint8{255, 0, 0}}},
		{"full to rgb", side{"yuv420p", bt601, full, red601Full}, side{"rgb24", noSpace, noRange, []uint8{255, 0, 0}}},
		{"yuvj to rgb", side{"yuvj420p", noSpace, noRange, red601Full}, side{"rgb24", noSpace, noRange, []uint8{255, 0, 0}}},
		{"bt709 to jpeg", side{"yuv420p", bt709, limited, red709}, side{"yuv420p", bt601, full, red601Full}},
		{"bt709 to bt601", side{"yuv420p", bt709, limited, red709}, side{"yuv420p", bt601, limited, red601}},
		{"full to unknown", side{"yuv420p", bt601, full, red601Full}, side{"yuv420p", noSpace, noRange, red601}},
		{"yuvj to unknown", side{"yuvj420p", noSpace, noRange, red601Full}, side{"yuv420p", noSpace, noRange, red601}},
		{"yuvj to full", side{"yuvj420p", noSpace, noRange, red601Full}, side{"yuv420p", noSpace, full, red601Full}},
		{"bt709 to unknown", side{"yuv420p", bt709, limited, red709}, side{"yuv444p", noSpace, noRange, red709}},
		{"unknown to bt709", side{"yuv420p", noSpace, noRange, red709}, side{"yuv444p", bt709, limited, red709}},
		{"gray to rgb", side{"gray", noSpace, noRange, []uint8{255}}, side{"rgb24", noSpace, noRange, []uint8{255, 255, 255}}},
		{"gray to yuv", side{"gray", noSpace, noRange, []uint8{255}}, side{"yuv420p", bt709, limited, []uint8{235, 128, 128}}},
		{"limited gray to rgb", side{"gray", noSpace, limited, []uint8{235}}, side{"rgb24", noSpace, noRange, []uint8{255, 255, 255}}},
		{"limited black gray to rgb", side{"gray", noSpace, limited, []uint8{16}}, side{"rgb24", noSpace, noRange, []uint8{0, 0, 0}}},
		{"limited gray to full", side{"gray", noSpace, limited, []uint8{235}}, side{"yuv420p", bt601, full, []uint8{255, 128, 128}}},
		{"limited gray to limited", side{"gray", noSpace, limited, []uint8{235}}, side{"yuv420p", bt709, limited, []uint8{235, 128, 128}}},
		{"limited gray to full gray", side{"gray", noSpace, limited, []uint8{235}}, side{"gray", noSpace, full, []uint8{255}}},
		{"full gray to limited gray", side{"gray", noSpace, full, []uint8{255}}, side{"gray", noSpace, limited, []uint8{235}}},
		{"limited gray to 16 bits", side{"gray", noSpace, limited, []uint8{235}}, side{"gray16le", noSpace, full, []uint8{255}}},
		{"full to limited gray", side{"yuv420p", bt601, full, []uint8{255, 128, 128}}, side{"gray", noSpace, limited, []uint8{235}}},
		{"bt709 to limited gray", side{"yuv420p", bt709, limited, []uint8{235, 128, 128}}, side{"gray", bt601, limited, []uint8{235}}},
		{"limited to full gray", side{"yuv420p", bt601, limited, []uint8{235, 128, 128}}, side{"gray", noSpace, noRange, []uint8{255}}},
		{"rgb to limited gray", side{"rgb24", noSpace, noRange, []uint8{255}}, side{"gray", noSpace, limited, []uint8{235}}},
		{"rgb to full gray", side{"rgb24", noSpace, noRange, []uint8{255}}, side{"gray", noSpace, noRange, []uint8{255}}},
		{"limited gray with alpha to rgb", side{"ya8", noSpace, limited, []uint8{235}}, side{"rgb24", noSpace, noRange, []uint8{255, 255, 255}}},
	} {
		for _, size := range []int{64, 32} {
			t.Run(test.name, func(t *testing.T) {
				src, err := frame.NewVideoFrame(0)
				require.NoError(t, err)
				defer src.Close()
				src.SetPixFmt(ff.AVUtil_get_pix_fmt(test.src.pixfmt))
				src.SetWidth(64)
				src.SetHeight(64)
				src.SetColorspace(test.src.space)
				src.SetColorRange(test.src.levels)
				require.NoError(t, src.AllocateBuffers())
				for plane, v := range test.src.values {
					data := src.Bytes(plane)
					for i := range data {
						data[i] = v
					}
				}

				par := videoCodecParameters(t, test.dst.pixfmt, size, size)
				par.SetColorSpace(test.dst.space)
				par.SetColorRange(test.dst.levels)
				r, err := NewResampler(par, 0, ff.AVUtil_rational(1, 25))
				require.NoError(t, err)
				defer r.Close()
				calls := 0
				require.NoError(t, r.Process(src, func(f frame.Frame) error {
					calls++
					dst := f.(*frame.VideoFrame)
					for i, want := range test.dst.values {
						if test.dst.pixfmt == "rgb24" {
							assert.InDelta(t, want, dst.Bytes(0)[i], 3, "component %d", i)
						} else {
							assert.InDelta(t, want, dst.Bytes(i)[0], 3, "plane %d", i)
						}
					}
					return nil
				}))
				assert.Equal(t, 1, calls)
			})
		}
	}
}

// RGB is converted to the target's color space, which its frame is labelled with
func TestVideoRescaler_Color_FromRGB(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for i := range 64 * 64 {
		img.Set(i%64, i/64, color.NRGBA{255, 0, 0, 255})
	}
	src, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer src.Close()
	require.NoError(t, src.FromImage(img))
	for _, test := range []struct {
		space  ff.AVColorSpace
		levels ff.AVColorRange
		want   []uint8
		label  ff.AVColorSpace
	}{
		{bt709, limited, []uint8{63, 102, 240}, bt709},
		{bt709, noRange, []uint8{63, 102, 240}, bt709},
		{bt601, full, []uint8{76, 85, 255}, bt601},
		{noSpace, noRange, []uint8{81, 90, 240}, bt601},
	} {
		par := videoCodecParameters(t, "yuv420p", 64, 64)
		par.SetColorSpace(test.space)
		par.SetColorRange(test.levels)
		r, err := NewResampler(par, 0, ff.AVUtil_rational(1, 25))
		require.NoError(t, err)
		require.NoError(t, r.Process(src, func(f frame.Frame) error {
			dst := f.(*frame.VideoFrame)
			for i, want := range test.want {
				assert.InDelta(t, want, dst.Bytes(i)[0], 3, "plane %d", i)
			}
			assert.Equal(t, test.label, dst.Colorspace())
			return nil
		}))
		require.NoError(t, r.Close())
	}
}

// A frame which only differs by the name of its color space isn't converted
func TestVideoRescaler_Color_Matches(t *testing.T) {
	src := newYUV420PFrame(t, 0, 64, 64)
	defer src.Close()
	src.SetColorspace(bt470bg)
	par := videoCodecParameters(t, "yuv420p", 64, 64)
	par.SetColorSpace(bt601)
	par.SetColorRange(limited)
	r, err := NewResampler(par, 0, ff.AVUtil_rational(1, 25))
	require.NoError(t, err)
	defer r.Close()
	require.NoError(t, r.Process(src, func(f frame.Frame) error {
		assert.Same(t, src, f)
		return nil
	}))
}

// A Go image is full range BT.601, whatever a frame had before it
func TestVideoRescaler_Color_FromImage(t *testing.T) {
	src := newYUV420PFrame(t, 0, 64, 64)
	defer src.Close()
	src.SetColorspace(bt709)
	src.SetColorRange(limited)

	img := image.NewYCbCr(image.Rect(0, 0, 64, 64), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = 235
	}
	for i := range img.Cb {
		img.Cb[i], img.Cr[i] = 128, 128
	}
	for _, test := range []struct {
		levels ff.AVColorRange
		want   uint8
	}{{full, 235}, {limited, 218}, {noRange, 218}} {
		require.NoError(t, src.FromImage(img))
		par := videoCodecParameters(t, "yuv420p", 64, 64)
		par.SetColorSpace(bt601)
		par.SetColorRange(test.levels)
		r, err := NewResampler(par, 0, ff.AVUtil_rational(1, 25))
		require.NoError(t, err)
		require.NoError(t, r.Process(src, func(f frame.Frame) error {
			assert.InDelta(t, test.want, f.(*frame.VideoFrame).Bytes(0)[0], 1)
			return nil
		}))
		require.NoError(t, r.Close())
	}

	// Gray is full range, and RGB has neither
	require.NoError(t, src.FromImage(image.NewGray(image.Rect(0, 0, 64, 64))))
	assert.Equal(t, noSpace, src.Colorspace())
	assert.Equal(t, full, src.ColorRange())
	require.NoError(t, src.FromImage(image.NewNRGBA(image.Rect(0, 0, 64, 64))))
	assert.Equal(t, noSpace, src.Colorspace())
	assert.Equal(t, noRange, src.ColorRange())
}
