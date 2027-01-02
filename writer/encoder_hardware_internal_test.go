package writer

import (
	"errors"
	"path/filepath"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A frame on the encoder's device isn't copied, unless it has to be converted
func TestWriter_Hardware_Passthrough(t *testing.T) {
	devices := hardware.Devices()
	if len(devices) == 0 {
		t.Skip("there's no device here")
	}
	for _, info := range devices {
		t.Run(info.Type.String()+info.Device, func(t *testing.T) {
			device, err := hardware.Open(info.Type, info.Device)
			require.NoError(t, err)
			defer device.Close()
			pool := func(d *hardware.Device, format ff.AVPixelFormat) *ff.AVBufferRef {
				pool, err := d.FramesContext(format, 256, 256, 2)
				if errors.Is(err, gomedia.ErrNotImplemented) {
					t.Skip(err)
				}
				require.NoError(t, err)
				t.Cleanup(func() { ff.AVUtil_buffer_unref(pool) })
				return pool
			}
			s := &surfaces{info: info, pool: pool(device, ff.AV_PIX_FMT_NV12), format: ff.AV_PIX_FMT_NV12}
			par := ff.AVCodec_parameters_alloc()
			defer ff.AVCodec_parameters_free(par)
			par.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
			par.SetPixelFormat(ff.AV_PIX_FMT_NV12)
			par.SetWidth(256)
			par.SetHeight(256)
			r, err := newVideoRescaler(par, ff.AVUtil_rational(1, 25))
			require.NoError(t, err)
			defer r.Close()
			r.video.surfaces = s

			upload := func(d *hardware.Device) *frame.VideoFrame {
				f, err := frame.NewVideoFrame(0)
				require.NoError(t, err)
				defer f.Close()
				f.SetPixFmt(ff.AV_PIX_FMT_NV12)
				f.SetWidth(256)
				f.SetHeight(256)
				require.NoError(t, f.AllocateBuffers())
				// As a decoder's, it's from another pool
				up, err := f.Upload(d)
				require.NoError(t, err)
				t.Cleanup(func() { up.Close() })
				return up
			}
			same := func(f *frame.VideoFrame) (same bool) {
				require.NoError(t, r.Process(f, func(got frame.Frame) error {
					same = got == frame.Frame(f)
					assert.Equal(t, same, got.(*frame.VideoFrame).IsHardware())
					return nil
				}))
				return same
			}
			up := upload(device)
			assert.True(t, same(up))
			up.SetCrop(2, 2, 0, 0)
			assert.False(t, same(up), "cropped")
			up.SetCrop(0, 0, 0, 0)
			assert.True(t, same(up))
			s.fixed = true
			assert.False(t, same(up), "another pool, which the encoder can't take")
			s.fixed = false
			up.SetCrop(0, 0, 16, 0)
			assert.False(t, same(up), "cropped at the right")
			up.SetCrop(0, 0, 0, 0)
			up.SetColorRange(ff.AVCOL_RANGE_JPEG)
			assert.False(t, same(up), "another range")

			// Another device of the same type is only the same one for VideoToolbox
			other, err := hardware.Open(info.Type, info.Device)
			require.NoError(t, err)
			defer other.Close()
			assert.Equal(t, info.Type == hardware.VideoToolbox, same(upload(other)))
		})
	}
}

// When an encoder doesn't open with any of a device's formats, the error has each reason
func TestEncoder_Hardware_Errors(t *testing.T) {
	first, second := errors.New("first"), errors.New("second")
	found := false
	for _, info := range hardware.Devices() {
		device, err := hardware.Open(info.Type, info.Device)
		require.NoError(t, err)
		defer device.Close()
		for _, c := range device.Codecs() {
			if !c.Encoder {
				continue
			}
			found = true
			par := ff.AVCodec_parameters_alloc()
			defer ff.AVCodec_parameters_free(par)
			par.SetPixelFormat(ff.AV_PIX_FMT_YUV420P)
			par.SetWidth(256)
			par.SetHeight(256)
			calls := 0
			_, err := openSurfaces(ff.AVCodec_find_encoder_by_name(c.Name), par, device, func(*surfaces, ff.AVPixelFormat, *ff.AVBufferRef) error {
				if calls++; calls == 1 {
					return first
				}
				return second
			})
			assert.ErrorIs(t, err, first)
			assert.Equal(t, calls > 1, errors.Is(err, second))
		}
	}
	if !found {
		t.Skip("there's no encoder for a device here")
	}
}

// A stream which is copied has a decoder, and doesn't use the device
func TestEncoder_Hardware_Copied(t *testing.T) {
	devices := hardware.Devices()
	if len(devices) == 0 {
		t.Skip("there's no device here")
	}
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	index, exists := r.BestStream(profile.Video)
	require.True(t, exists)
	e, err := NewEncoder(func(*ff.AVPacket) error { return nil })
	require.NoError(t, err)
	defer e.Close()
	for i, info := range devices {
		device, err := hardware.Open(info.Type, info.Device)
		require.NoError(t, err)
		defer device.Close()
		e.SetHardware(device)
		assert.NoError(t, e.Add(i, r.Streams()[index]), info.Type)
	}
}

// Hardware encoders need a device of their own type, when they're given one. Those which
// only take frames on a device need one, and software ones don't use it.
func TestEncoder_Hardware_Device(t *testing.T) {
	devices := hardware.Devices()
	for _, name := range []string{"h264_vaapi", "h264_vulkan", "ffv1_vulkan", "h264_d3d12va"} {
		codec := ff.AVCodec_find_encoder_by_name(name)
		if codec == nil {
			continue
		}
		t.Run(name, func(t *testing.T) {
			assert.True(t, surfacesOnly(codec))

			// The format is that of the pixels, as the device's own isn't a choice
			p, err := profile.NewVideoProfile(name)
			require.NoError(t, err)
			require.NoError(t, p.Set(profile.OptionPixelFormat, "p010le"))
			assert.Error(t, p.Set(profile.OptionPixelFormat, "p010el"))
			require.NoError(t, p.Set(profile.OptionPixelFormat, nil))
			require.NoError(t, p.Set(profile.OptionWidth, 256))
			require.NoError(t, p.Set(profile.OptionHeight, 256))
			require.NoError(t, p.Set(profile.OptionFrameRate, 25.0))

			e, err := NewEncoder(func(*ff.AVPacket) error { return nil })
			require.NoError(t, err)
			defer e.Close()
			if device, err := hardware.DefaultEncoder(codec); err == nil {
				device.Close()
			} else {
				assert.ErrorIs(t, err, gomedia.ErrNotFound)
				assert.ErrorIs(t, e.CheckEncoder(p), gomedia.ErrNotFound)
			}
			for _, info := range devices {
				device, err := hardware.Open(info.Type, info.Device)
				require.NoError(t, err)
				defer device.Close()
				if device.Encoder(codec) == ff.AV_PIX_FMT_NONE {
					e.SetHardware(device)
					assert.ErrorIs(t, e.CheckEncoder(p), gomedia.ErrBadParameter)
				}
			}
		})
	}
	for _, name := range []string{"libx264", "mpeg4", "h264_videotoolbox", "h264_nvenc", "h264_qsv", "h264_amf"} {
		codec := ff.AVCodec_find_encoder_by_name(name)
		if codec == nil {
			continue
		}
		assert.False(t, surfacesOnly(codec), name)
		par := ff.AVCodec_parameters_alloc()
		defer ff.AVCodec_parameters_free(par)
		par.SetPixelFormat(ff.AV_PIX_FMT_NV12)
		for _, info := range devices {
			device, err := hardware.Open(info.Type, info.Device)
			require.NoError(t, err)
			defer device.Close()
			if device.Encoder(codec) != ff.AV_PIX_FMT_NONE {
				continue
			}
			s, err := openSurfaces(codec, par, device, nil)
			assert.Nil(t, s)
			if name == "libx264" || name == "mpeg4" {
				assert.NoError(t, err, name)
			} else {
				assert.ErrorIs(t, err, gomedia.ErrBadParameter, name)
			}
		}
	}
}
