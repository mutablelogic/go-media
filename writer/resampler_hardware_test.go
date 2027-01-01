package writer

import (
	"bytes"
	"errors"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A frame on a device is encoded as the same frame in memory is
func TestVideoRescaler_Hardware(t *testing.T) {
	devices := hardware.Devices()
	if len(devices) == 0 {
		t.Skip("there's no device here")
	}
	src, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer src.Close()
	src.SetPixFmt(ff.AV_PIX_FMT_NV12)
	src.SetWidth(320)
	src.SetHeight(240)
	src.SetColorspace(ff.AVCOL_SPC_BT709)
	src.SetColorRange(ff.AVCOL_RANGE_MPEG)
	require.NoError(t, src.AllocateBuffers())
	for plane := range 2 {
		data := src.Bytes(plane)
		for i := range data {
			data[i] = uint8(16 + i*3%200)
		}
	}

	for _, info := range devices {
		t.Run(info.Type.String()+info.Device, func(t *testing.T) {
			device, err := hardware.Open(info.Type, info.Device)
			require.NoError(t, err)
			defer device.Close()
			up, err := src.Upload(device)
			if errors.Is(err, gomedia.ErrNotImplemented) {
				t.Skip(err)
			}
			require.NoError(t, err)
			defer up.Close()

			// To another format, and to the same one, which isn't converted
			for _, format := range []ff.AVPixelFormat{ff.AV_PIX_FMT_YUV420P, ff.AV_PIX_FMT_NV12} {
				par := ff.AVCodec_parameters_alloc()
				defer ff.AVCodec_parameters_free(par)
				par.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
				par.SetPixelFormat(format)
				par.SetWidth(320)
				par.SetHeight(240)
				r, err := NewResampler(par, 0, ff.AVUtil_rational(1, 25))
				require.NoError(t, err)
				defer r.Close()

				var rows [2][]byte
				for i, f := range []*frame.VideoFrame{src, up} {
					require.NoError(t, r.Process(f, func(out frame.Frame) error {
						f := out.(*frame.VideoFrame)
						assert.Equal(t, format, f.PixFmt())
						assert.Equal(t, int64(i), f.Pts())
						assert.Equal(t, ff.AVCOL_SPC_BT709, f.Colorspace())
						for y := range f.Height() {
							rows[i] = append(rows[i], f.Bytes(0)[y*f.Linesize(0):][:f.Width()]...)
						}
						return nil
					}))
				}
				assert.Len(t, rows[1], 320*240)
				assert.True(t, bytes.Equal(rows[0], rows[1]), format)
			}
			assert.True(t, up.IsHardware())

			// An encoder which takes frames on the device is given the frame as it is, unless
			// it's another size or range, which can't be converted there
			for _, test := range []struct {
				width         int
				frame, target ff.AVColorRange
				match         bool
			}{
				{320, limited, noRange, true},
				{320, noRange, limited, true},
				{320, full, full, true},
				{320, full, noRange, false},
				{640, limited, noRange, false},
			} {
				par := ff.AVCodec_parameters_alloc()
				defer ff.AVCodec_parameters_free(par)
				par.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
				par.SetPixelFormat(up.PixFmt())
				par.SetWidth(test.width)
				par.SetHeight(240)
				par.SetColorRange(test.target)
				up.SetColorRange(test.frame)
				r, err := NewResampler(par, 0, ff.AVUtil_rational(1, 25))
				require.NoError(t, err)
				defer r.Close()
				var got frame.Frame
				err = r.Process(up, func(f frame.Frame) error { got = f; return nil })
				if test.match {
					require.NoError(t, err, test)
					assert.Same(t, up, got)
				} else {
					assert.ErrorIs(t, err, gomedia.ErrNotImplemented, test)
					assert.Nil(t, got)
				}
			}
		})
	}
}
