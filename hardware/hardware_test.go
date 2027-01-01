package hardware_test

import (
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	hardware "github.com/mutablelogic/go-media/hardware"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// eachDevice runs a test with each device there is here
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
			fn(t, device)
		})
	}
}

func TestType(t *testing.T) {
	var typ hardware.Type
	require.NoError(t, typ.UnmarshalText([]byte(" CUDA ")))
	assert.Equal(t, hardware.CUDA, typ)
	assert.ErrorIs(t, typ.UnmarshalText([]byte("abacus")), gomedia.ErrBadParameter)
	assert.ErrorIs(t, typ.UnmarshalText([]byte("none")), gomedia.ErrBadParameter)
	assert.Equal(t, hardware.CUDA, typ, "an error leaves it as it was")

	data, err := json.Marshal(hardware.Info{Type: hardware.VAAPI, Device: "/dev/dri/renderD128"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"vaapi","device":"/dev/dri/renderD128"}`, string(data))
	var info hardware.Info
	require.NoError(t, json.Unmarshal(data, &info))
	assert.Equal(t, hardware.VAAPI, info.Type)
}

// The types which Default tries come first, in its order
func TestTypes(t *testing.T) {
	types := hardware.Types()
	if runtime.GOOS == "darwin" {
		require.NotEmpty(t, types)
	}
	var want []hardware.Type
	for _, p := range hardware.PreferredFor(runtime.GOOS) {
		for _, typ := range types {
			if typ == p {
				want = append(want, typ)
			}
		}
	}
	assert.Equal(t, want, types[:len(want)])
}

func TestDescribe(t *testing.T) {
	for _, test := range []struct {
		message, want string
		software      bool
	}{
		{"Device 0 selected: llvmpipe (LLVM 19.1.7, 128 bits) (software) (0x0)", "llvmpipe (LLVM 19.1.7, 128 bits)", true},
		{"Device 1 selected: NVIDIA Tegra Orin (nvgpu) (integrated) (0x97ba03d7)", "NVIDIA Tegra Orin (nvgpu)", false},
		{"VAAPI driver: Mesa Gallium driver 25.0.7 for AMD Radeon.", "Mesa Gallium driver 25.0.7 for AMD Radeon", false},
		{"Using device 10de:2684 (NVIDIA GeForce RTX 4090).", "NVIDIA GeForce RTX 4090", false},
		{"Using device 1414:008c (Microsoft Basic Render Driver).", "Microsoft Basic Render Driver", true},
		{"Something else", "", false},
	} {
		got, software := hardware.Describe("GPU listing:", test.message)
		assert.Equal(t, test.want, got)
		assert.Equal(t, test.software, software, test.message)
	}
}

// Direct3D opens its default device for an index there isn't
func TestMissing(t *testing.T) {
	assert.True(t, hardware.Missing(hardware.Info{Type: hardware.D3D11VA, Device: "3"}))
	assert.False(t, hardware.Missing(hardware.Info{Type: hardware.D3D11VA, Device: "3", Description: "A GPU"}))
	assert.False(t, hardware.Missing(hardware.Info{Type: hardware.D3D12VA, Device: "0"}))
	assert.False(t, hardware.Missing(hardware.Info{Type: hardware.CUDA, Device: "3"}))
}

// A device which can't be used doesn't hide those after it
func TestSearch(t *testing.T) {
	gpu := func(typ hardware.Type, index string) hardware.Info {
		return hardware.Info{Type: typ, Device: index, Description: "GPU " + index}
	}
	software := hardware.Info{Type: hardware.Vulkan, Device: "0", Description: "llvmpipe", Software: true}
	cuda, vulkan := []hardware.Type{hardware.CUDA}, []hardware.Type{hardware.CUDA, hardware.Vulkan}

	devices := []hardware.Info{gpu(hardware.CUDA, "1"), gpu(hardware.CUDA, "3")}
	assert.Equal(t, devices, hardware.List(cuda, devices...))
	got, err := hardware.First(cuda, devices...)
	require.NoError(t, err)
	assert.Equal(t, devices[0], got)

	// Software is listed, but isn't the default
	devices = []hardware.Info{software, gpu(hardware.Vulkan, "1")}
	assert.Equal(t, devices, hardware.List(vulkan, devices...))
	got, err = hardware.First(vulkan, devices...)
	require.NoError(t, err)
	assert.Equal(t, devices[1], got)

	// There's one reason for each type
	_, err = hardware.First(vulkan, software)
	require.ErrorIs(t, err, gomedia.ErrNotFound)
	assert.Equal(t, gomedia.ErrNotFound.Error()+`: no cuda device "0"; vulkan only has llvmpipe, which uses the CPU`, err.Error())
	_, err = hardware.First(nil)
	assert.ErrorIs(t, err, gomedia.ErrNotFound)

	// Direct3D's default device again, for an index there isn't
	devices = []hardware.Info{gpu(hardware.D3D12VA, "0"), {Type: hardware.D3D12VA, Device: "1"}, {Type: hardware.D3D12VA, Device: "2"}}
	assert.Equal(t, devices[:1], hardware.List([]hardware.Type{hardware.D3D12VA}, devices...))
}

// The reason is what FFmpeg logged as an error, or else the last it logged
func TestOpenError(t *testing.T) {
	line := func(level ff.AVLog, text string) ff.AVLogLine {
		return ff.AVLogLine{Level: level, Message: text + ".\n"}
	}
	info, external := hardware.Info{Type: hardware.VAAPI}, errors.New("external")
	verbose := []ff.AVLogLine{line(ff.AV_LOG_VERBOSE, "Next"), line(ff.AV_LOG_VERBOSE, "No render device"), line(ff.AV_LOG_VERBOSE, "No display")}
	prefix := gomedia.ErrNotFound.Error() + ": no vaapi device: "
	assert.EqualError(t, hardware.OpenError(info, external), prefix+"external")
	assert.EqualError(t, hardware.OpenError(info, external, verbose...), prefix+"No render device, No display")
	assert.EqualError(t, hardware.OpenError(info, external, append(verbose, line(ff.AV_LOG_ERROR, "Failed"))...), prefix+"Failed")
}

// Only frames which a device never has aren't implemented
func TestFramesError(t *testing.T) {
	// These are the same on every platform
	const ENOMEM, EINVAL = 12, 22
	assert.Equal(t, gomedia.ErrNotImplemented, hardware.FramesError(ff.AVError(-EINVAL)))
	assert.Equal(t, gomedia.ErrInternalError, hardware.FramesError(ff.AVError(-ENOMEM)))
	assert.Equal(t, gomedia.ErrInternalError, hardware.FramesError(ff.AVError(ff.AVERROR_EXTERNAL)))
}

func TestOpenErrors(t *testing.T) {
	_, err := hardware.Open(hardware.Type(ff.AV_HWDEVICE_TYPE_NONE), "")
	assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	_, err = hardware.Open(hardware.Type(ff.AV_HWDEVICE_TYPE_MEDIACODEC), "") // Android's
	assert.ErrorIs(t, err, gomedia.ErrNotImplemented)

	types := hardware.Types()
	if len(types) == 0 {
		t.Skip("FFmpeg isn't built with any type of device")
	}
	_, err = hardware.Open(types[0], "", hardware.WithOption("", "value"))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	for _, typ := range types {
		switch typ {
		case hardware.CUDA, hardware.Vulkan, hardware.VAAPI, hardware.VideoToolbox, hardware.D3D11VA, hardware.D3D12VA:
			_, err := hardware.Open(typ, "99")
			require.ErrorIs(t, err, gomedia.ErrNotFound)
			assert.Contains(t, err.Error(), typ.String()+` "99"`)
			t.Log(err)
		}
	}
}

func TestDefault(t *testing.T) {
	device, err := hardware.Default()
	if err != nil {
		require.ErrorIs(t, err, gomedia.ErrNotFound)
		assert.Equal(t, 1, strings.Count(err.Error(), gomedia.ErrNotFound.Error()))
		t.Skip(err)
	}
	defer device.Close()
	assert.False(t, device.Info().Software)
	assert.Contains(t, hardware.PreferredFor(runtime.GOOS), device.Type())
	assert.Contains(t, device.String(), device.Type().String())
}

func TestDevices(t *testing.T) {
	seen := map[[2]string]bool{}
	for _, info := range hardware.Devices() {
		t.Log(info)
		key := [2]string{info.Type.String(), info.Device}
		assert.False(t, seen[key], "%v is there twice", key)
		seen[key] = true
	}
}

// A device is released once whatever uses it is
func TestClose(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		codec := ff.AVCodec_find_decoder(ff.AV_CODEC_ID_H264)
		ctx := ff.AVCodec_alloc_context(codec)
		require.NotNil(t, ctx)
		defer ff.AVCodec_free_context(ctx)
		ref := device.Context()
		require.NoError(t, ctx.SetHWDeviceContext(ref))
		assert.Equal(t, 3, ff.AVUtil_buffer_get_ref_count(ref), "the device's, the codec's and this")
		ff.AVUtil_buffer_unref(ref)

		require.NoError(t, device.Close())
		require.NoError(t, device.Close())
		assert.Nil(t, device.Context())
		assert.Nil(t, device.Codecs())
		assert.Equal(t, 1, ff.AVUtil_buffer_get_ref_count(ctx.HWDeviceContext()))
		assert.Equal(t, device.Type(), hardware.Type(ff.AVUtil_hwdevice_ctx(ctx.HWDeviceContext()).Type()))
	})
}

func TestCodecs(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device) {
		// More than one asks at once
		var wg sync.WaitGroup
		results := make([][]hardware.Codec, 4)
		for i := range results {
			wg.Go(func() { results[i] = device.Codecs() })
		}
		wg.Wait()
		for _, result := range results {
			assert.Equal(t, results[0], result)
		}
		ref := device.Context()
		if device.Type() != hardware.QSV { // Its decoders each leak a pool of frames in FFmpeg 8.0 to 8.0.3
			assert.Equal(t, 2, ff.AVUtil_buffer_get_ref_count(ref), "a codec still uses the device")
		}
		ff.AVUtil_buffer_unref(ref)

		for _, codec := range results[0] {
			t.Log(codec)
			assert.NotEmpty(t, codec.Formats)
			if codec.Encoder {
				assert.NotNil(t, ff.AVCodec_find_encoder_by_name(codec.Name))
			} else {
				assert.NotNil(t, ff.AVCodec_find_decoder_by_name(codec.Name))
			}
			codec.Formats[0] = "changed"
		}
		for _, codec := range device.Codecs() {
			assert.NotContains(t, codec.Formats, "changed")
		}
	})
}

// Each sample is a picture which its decoder decodes in software, or a device which
// can't would look the same as a sample which is wrong
func TestSamples(t *testing.T) {
	files, err := os.ReadDir("samples")
	require.NoError(t, err)
	require.Len(t, files, 11)
	for _, file := range files {
		name := strings.TrimSuffix(file.Name(), ".bin")
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile("samples/" + file.Name())
			require.NoError(t, err)
			id, ten := strings.CutSuffix(name, "_10")
			var opaque uintptr
			var codec *ff.AVCodec
			for c := ff.AVCodec_iterate(&opaque); c != nil; c = ff.AVCodec_iterate(&opaque) {
				// FFmpeg's own AV1 decoder only decodes with a device
				if c.IsDecoder() && c.ID().Name() == id && c.WrapperName() != "cuvid" && c.WrapperName() != "qsv" && !(id == "av1" && c.Name() == "av1") {
					codec = c
					break
				}
			}
			if codec == nil {
				t.Skip("there's no decoder")
			}

			ctx, packet, frame := ff.AVCodec_alloc_context(codec), ff.AVCodec_packet_alloc(), ff.AVUtil_frame_alloc()
			defer ff.AVCodec_free_context(ctx)
			defer ff.AVCodec_packet_free(packet)
			defer ff.AVUtil_frame_free(frame)
			require.NoError(t, ff.AVCodec_open(ctx, codec, nil))
			require.NoError(t, ff.AVCodec_packet_from_data(packet, data))
			require.NoError(t, ff.AVCodec_send_packet(ctx, packet))
			require.NoError(t, ff.AVCodec_send_packet(ctx, nil))
			require.NoError(t, ff.AVCodec_receive_frame(ctx, frame))
			assert.Equal(t, 256, frame.Width())
			assert.Equal(t, 256, frame.Height())
			assert.Equal(t, ten, strings.Contains(frame.PixFmt().String(), "p10"), frame.PixFmt())
		})
	}
}
