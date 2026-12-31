package ffmpeg_test

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"slices"
	"syscall"
	"testing"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

const hwSample = "../../etc/test/sample.mp4"

// hwTypes returns the device types FFmpeg is built with
func hwTypes() []ff.AVHWDeviceType {
	var types []ff.AVHWDeviceType
	for t := ff.AVUtil_hwdevice_iterate_types(ff.AV_HWDEVICE_TYPE_NONE); t != ff.AV_HWDEVICE_TYPE_NONE; t = ff.AVUtil_hwdevice_iterate_types(t) {
		types = append(types, t)
	}
	return types
}

// eachDevice runs a test with each type of device, which is skipped for those which
// don't open here
func eachDevice(t *testing.T, fn func(*testing.T, ff.AVHWDeviceType, *ff.AVBufferRef)) {
	t.Helper()
	types := hwTypes()
	if len(types) == 0 {
		t.Skip("FFmpeg isn't built with any type of device")
	}
	for _, typ := range types {
		t.Run(typ.String(), func(t *testing.T) {
			device, err := ff.AVUtil_hwdevice_ctx_create(typ, "", nil)
			if err != nil {
				t.Skipf("no %v device: %v", typ, err)
			}
			t.Cleanup(func() { ff.AVUtil_buffer_unref(device) })
			fn(t, typ, device)
		})
	}
}

// newHWFrames returns a pool of NV12 frames, or skips the test when the device has none
func newHWFrames(t *testing.T, device *ff.AVBufferRef, width, height, size int) *ff.AVBufferRef {
	t.Helper()
	constraints := ff.AVUtil_hwdevice_get_hwframe_constraints(device)
	if constraints == nil {
		t.Skip("the device doesn't have frames")
	}
	defer ff.AVUtil_hwframe_constraints_free(constraints)
	if formats := constraints.SoftwareFormats(); formats != nil && !slices.Contains(formats, ff.AV_PIX_FMT_NV12) {
		t.Skip("the device doesn't have NV12 frames")
	}
	require.NotEmpty(t, constraints.Formats())

	frames := ff.AVUtil_hwframe_ctx_alloc(device)
	require.NotNil(t, frames)
	t.Cleanup(func() { ff.AVUtil_buffer_unref(frames) })
	ctx := ff.AVUtil_hwframe_ctx(frames)
	ctx.SetFormat(constraints.Formats()[0])
	ctx.SetSoftwareFormat(ff.AV_PIX_FMT_NV12)
	ctx.SetSize(width, height)
	ctx.SetInitialPoolSize(size)
	if err := ff.AVUtil_hwframe_ctx_init(frames); err != nil {
		// Such as Vulkan on a Raspberry Pi, whose device opens
		t.Skipf("the device can't make frames: %v", err)
	}
	return frames
}

// newNV12 returns a frame in memory with a pattern
func newNV12(t *testing.T, width, height int) *ff.AVFrame {
	t.Helper()
	frame := newFrame(t)
	frame.SetPixFmt(ff.AV_PIX_FMT_NV12)
	frame.SetWidth(width)
	frame.SetHeight(height)
	require.NoError(t, ff.AVUtil_frame_get_buffer(frame, false))
	for plane := range 2 {
		data, stride := frame.Bytes(plane), frame.Linesize(plane)
		for i := range data {
			data[i] = byte(i/stride*3 + i%stride*5 + plane*64)
		}
	}
	return frame
}

// luma returns the first plane of a frame, without what pads its lines
func luma(frame *ff.AVFrame) []byte {
	var result []byte
	data, stride := frame.Bytes(0), frame.Linesize(0)
	for y := range frame.Height() {
		result = append(result, data[y*stride:y*stride+frame.Width()]...)
	}
	return result
}

// decodeSample decodes the sample's video, with a decoder which setup is given before
// it's opened, and calls fn with up to max frames
func decodeSample(t *testing.T, max int, setup func(*ff.AVCodec, *ff.AVCodecContext), fn func(*ff.AVCodecContext, *ff.AVFrame)) error {
	t.Helper()
	input, err := ff.AVFormat_open_url(hwSample, nil, nil)
	require.NoError(t, err)
	defer ff.AVFormat_close_input(input)
	require.NoError(t, ff.AVFormat_find_stream_info(input, nil))
	index, codec, err := ff.AVFormat_find_best_stream(input, ff.AVMEDIA_TYPE_VIDEO, -1, -1)
	require.NoError(t, err)

	ctx := ff.AVCodec_alloc_context(codec)
	require.NotNil(t, ctx)
	defer ff.AVCodec_free_context(ctx)
	require.NoError(t, ff.AVCodec_parameters_to_context(ctx, input.Stream(index).CodecPar()))
	if setup != nil {
		setup(codec, ctx)
	}
	require.NoError(t, ff.AVCodec_open(ctx, codec, nil))

	packet := ff.AVCodec_packet_alloc()
	defer ff.AVCodec_packet_free(packet)
	frame := newFrame(t)
	for count := 0; count < max; {
		if err := ff.AVFormat_read_frame(input, packet); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		if packet.StreamIndex() == index {
			if err := ff.AVCodec_send_packet(ctx, packet); err != nil {
				return err
			}
			for count < max {
				if err := ff.AVCodec_receive_frame(ctx, frame); errors.Is(err, syscall.EAGAIN) {
					break
				} else if err != nil {
					return err
				}
				fn(ctx, frame)
				count++
			}
		}
		ff.AVCodec_packet_unref(packet)
	}
	return nil
}

////////////////////////////////////////////////////////////////////////////////
// TESTS WHICH NEED NO DEVICE

func Test_hwdevice_types(t *testing.T) {
	for _, typ := range hwTypes() {
		assert.NotEqual(t, "none", typ.String())
		assert.Equal(t, typ, ff.AVUtil_hwdevice_find_type_by_name(typ.String()))
	}
	assert.Equal(t, ff.AV_HWDEVICE_TYPE_CUDA, ff.AVUtil_hwdevice_find_type_by_name("cuda"))
	assert.Equal(t, ff.AV_HWDEVICE_TYPE_NONE, ff.AVUtil_hwdevice_find_type_by_name("nosuchtype"))
	assert.Equal(t, "none", ff.AV_HWDEVICE_TYPE_NONE.String())

	data, err := json.Marshal(ff.AV_HWDEVICE_TYPE_VAAPI)
	assert.NoError(t, err)
	assert.Equal(t, `"vaapi"`, string(data))
}

func Test_hwdevice_error(t *testing.T) {
	device, err := ff.AVUtil_hwdevice_ctx_create(ff.AV_HWDEVICE_TYPE_NONE, "", nil)
	assert.Error(t, err)
	assert.Nil(t, device)
	assert.Nil(t, ff.AVUtil_hwdevice_ctx(nil))
	assert.Nil(t, ff.AVUtil_hwframe_ctx(nil))
	ff.AVUtil_buffer_unref(nil)
	ff.AVUtil_hwframe_constraints_free(nil)
}

func Test_hwconfig(t *testing.T) {
	var opaque uintptr
	for codec := ff.AVCodec_iterate(&opaque); codec != nil; codec = ff.AVCodec_iterate(&opaque) {
		for i := 0; ; i++ {
			config := ff.AVCodec_get_hw_config(codec, i)
			if config == nil {
				break
			}
			assert.NotZero(t, config.Methods(), codec.Name())
			assert.NotEmpty(t, config.Methods().String())
			if config.Methods().Is(ff.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX) {
				assert.NotEqual(t, ff.AV_HWDEVICE_TYPE_NONE, config.DeviceType(), codec.Name())
			}
			if codec.IsDecoder() {
				assert.True(t, ff.AVUtil_pix_fmt_is_hwaccel(config.PixFmt()), codec.Name())
			}
		}
	}
	png := ff.AVCodec_find_decoder(ff.AV_CODEC_ID_PNG)
	require.NotNil(t, png)
	assert.Nil(t, ff.AVCodec_get_hw_config(png, 0))
	assert.Empty(t, png.WrapperName())
	if x264 := ff.AVCodec_find_encoder_by_name("libx264"); x264 != nil {
		assert.Equal(t, "libx264", x264.WrapperName())
	}
	assert.Equal(t, "AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX|AV_CODEC_HW_CONFIG_METHOD_INTERNAL",
		(ff.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX | ff.AV_CODEC_HW_CONFIG_METHOD_INTERNAL).String())
}

// A decoder with no device can't decode to a hardware format
func Test_hwformat_fallback(t *testing.T) {
	var frames int
	assert.NoError(t, decodeSample(t, 5, func(_ *ff.AVCodec, ctx *ff.AVCodecContext) {
		assert.NoError(t, ctx.SetHWFormat(ff.AV_PIX_FMT_CUDA, false))
	}, func(_ *ff.AVCodecContext, frame *ff.AVFrame) {
		assert.False(t, ff.AVUtil_pix_fmt_is_hwaccel(frame.PixFmt()))
		assert.Nil(t, frame.HWFramesContext())
		frames++
	}))
	assert.Equal(t, 5, frames)
}

// It's an error for a decoder which can't decode to any hardware format, or when
// decoding, for one which can but has no device
func Test_hwformat_required(t *testing.T) {
	ctx := ff.AVCodec_alloc_context(ff.AVCodec_find_decoder(ff.AV_CODEC_ID_PNG))
	defer ff.AVCodec_free_context(ctx)
	assert.NoError(t, ctx.SetHWFormat(ff.AV_PIX_FMT_CUDA, false))
	assert.Error(t, ctx.SetHWFormat(ff.AV_PIX_FMT_CUDA, true))

	assert.Error(t, decodeSample(t, 5, func(codec *ff.AVCodec, ctx *ff.AVCodecContext) {
		config := ff.AVCodec_get_hw_config(codec, 0)
		if config == nil {
			t.Skipf("%v has no hardware formats", codec.Name())
		}
		assert.NoError(t, ctx.SetHWFormat(config.PixFmt(), true))
	}, func(_ *ff.AVCodecContext, frame *ff.AVFrame) {
		t.Error("a frame was decoded in software")
	}))
}

func Test_hwformat_reset(t *testing.T) {
	var frames int
	assert.NoError(t, decodeSample(t, 1, func(codec *ff.AVCodec, ctx *ff.AVCodecContext) {
		if config := ff.AVCodec_get_hw_config(codec, 0); config != nil {
			assert.NoError(t, ctx.SetHWFormat(config.PixFmt(), true))
		}
		assert.NoError(t, ctx.SetHWFormat(ff.AV_PIX_FMT_NONE, false))
	}, func(*ff.AVCodecContext, *ff.AVFrame) { frames++ }))
	assert.Equal(t, 1, frames)
}

////////////////////////////////////////////////////////////////////////////////
// TESTS WITH EACH DEVICE

func Test_hwdevice_create(t *testing.T) {
	eachDevice(t, func(t *testing.T, typ ff.AVHWDeviceType, device *ff.AVBufferRef) {
		assert.Equal(t, typ, ff.AVUtil_hwdevice_ctx(device).Type())
		assert.Equal(t, 1, ff.AVUtil_buffer_get_ref_count(device))

		// The same type is the same device
		same, err := ff.AVUtil_hwdevice_ctx_create_derived(typ, device)
		require.NoError(t, err)
		assert.Equal(t, 2, ff.AVUtil_buffer_get_ref_count(device))
		ff.AVUtil_buffer_unref(same)

		// A codec and a filter each have a reference
		ctx := ff.AVCodec_alloc_context(ff.AVCodec_find_decoder(ff.AV_CODEC_ID_H264))
		assert.Nil(t, ctx.HWDeviceContext())
		require.NoError(t, ctx.SetHWDeviceContext(device))
		require.NoError(t, ctx.SetHWDeviceContext(device))
		assert.Equal(t, typ, ff.AVUtil_hwdevice_ctx(ctx.HWDeviceContext()).Type())
		assert.Equal(t, 2, ff.AVUtil_buffer_get_ref_count(device))
		require.NoError(t, ctx.SetHWDeviceContext(nil))
		assert.Nil(t, ctx.HWDeviceContext())
		assert.Equal(t, 1, ff.AVUtil_buffer_get_ref_count(device))
		require.NoError(t, ctx.SetHWDeviceContext(device))
		ff.AVCodec_free_context(ctx)
		assert.Equal(t, 1, ff.AVUtil_buffer_get_ref_count(device))

		graph := ff.AVFilterGraph_alloc()
		filter := allocFilter(t, graph, "hwupload", "up")
		assert.Nil(t, filter.HWDeviceContext())
		require.NoError(t, filter.SetHWDeviceContext(device))
		assert.NotNil(t, filter.HWDeviceContext())
		ff.AVFilterGraph_free(graph)
		assert.Equal(t, 1, ff.AVUtil_buffer_get_ref_count(device))
	})
}

func Test_hwframe_transfer(t *testing.T) {
	eachDevice(t, func(t *testing.T, typ ff.AVHWDeviceType, device *ff.AVBufferRef) {
		frames := newHWFrames(t, device, 320, 240, 4)
		ctx := ff.AVUtil_hwframe_ctx(frames)
		assert.Equal(t, typ, ff.AVUtil_hwdevice_ctx(ctx.Device()).Type())
		assert.Equal(t, ff.AV_PIX_FMT_NV12, ctx.SoftwareFormat())
		assert.Equal(t, []int{320, 240, 4}, []int{ctx.Width(), ctx.Height(), ctx.InitialPoolSize()})

		constraints := ff.AVUtil_hwdevice_get_hwframe_constraints(device)
		defer ff.AVUtil_hwframe_constraints_free(constraints)
		minWidth, minHeight := constraints.MinSize()
		maxWidth, maxHeight := constraints.MaxSize()
		assert.True(t, minWidth <= 320 && minHeight <= 240 && maxWidth >= 320 && maxHeight >= 240)
		assert.LessOrEqual(t, maxWidth, math.MaxInt32)

		for _, direction := range []ff.AVHWFrameTransferDirection{ff.AV_HWFRAME_TRANSFER_DIRECTION_FROM, ff.AV_HWFRAME_TRANSFER_DIRECTION_TO} {
			formats, err := ff.AVUtil_hwframe_transfer_get_formats(frames, direction)
			require.NoError(t, err)
			assert.Contains(t, formats, ff.AV_PIX_FMT_NV12)
		}

		src, hw, dst := newNV12(t, 320, 240), newFrame(t), newFrame(t)
		require.NoError(t, ff.AVUtil_hwframe_get_buffer(frames, hw))
		assert.Equal(t, ctx.Format(), hw.PixFmt())
		require.NotNil(t, hw.HWFramesContext())
		for plane := range 4 {
			assert.Nil(t, hw.Bytes(plane), "a frame on a device isn't in memory")
		}
		require.NoError(t, ff.AVUtil_hwframe_transfer_data(hw, src))
		require.NoError(t, ff.AVUtil_hwframe_transfer_data(dst, hw))
		assert.Equal(t, ff.AV_PIX_FMT_NV12, dst.PixFmt())
		assert.True(t, string(luma(src)) == string(luma(dst)), "the picture is the same")

		// A mapping, which some devices don't have
		mapped := newFrame(t)
		mapped.SetPixFmt(ff.AV_PIX_FMT_NV12)
		if err := ff.AVUtil_hwframe_map(mapped, hw, ff.AV_HWFRAME_MAP_READ); err == nil {
			assert.True(t, string(luma(src)) == string(luma(mapped)), "the mapped picture is the same")
		} else {
			t.Logf("not mapped: %v", err)
		}
	})
}

func Test_hwframe_filter(t *testing.T) {
	eachDevice(t, func(t *testing.T, typ ff.AVHWDeviceType, device *ff.AVBufferRef) {
		newHWFrames(t, device, 320, 240, 4)
		graph := newFilterGraph(t)
		source := initFilter(t, graph, "buffer", "in", "video_size=320x240:pix_fmt=nv12:time_base=1/25")
		upload := allocFilter(t, graph, "hwupload", "up")
		require.NoError(t, upload.SetHWDeviceContext(device))
		require.NoError(t, ff.AVFilterContext_init_str(upload, ""))
		download := initFilter(t, graph, "hwdownload", "down", "")
		format := initFilter(t, graph, "format", "format", "pix_fmts=nv12")
		sink := initFilter(t, graph, "buffersink", "out", "")
		link(t, source, upload, download, format, sink)
		require.NoError(t, ff.AVFilterGraph_config(graph))

		src, dst := newNV12(t, 320, 240), newFrame(t)
		require.NoError(t, ff.AVBufferSrc_write_frame(source, src))
		require.NoError(t, ff.AVBufferSink_get_frame(sink, dst))
		assert.True(t, string(luma(src)) == string(luma(dst)), "the picture is the same")
	})
}

func Test_hwdecode(t *testing.T) {
	const max = 10
	var want [][]byte
	require.NoError(t, decodeSample(t, max, nil, func(_ *ff.AVCodecContext, frame *ff.AVFrame) {
		want = append(want, luma(frame))
	}))
	require.Len(t, want, max)

	eachDevice(t, func(t *testing.T, typ ff.AVHWDeviceType, device *ff.AVBufferRef) {
		var got int
		format := ff.AV_PIX_FMT_NONE
		err := decodeSample(t, max, func(codec *ff.AVCodec, ctx *ff.AVCodecContext) {
			for i := 0; ; i++ {
				config := ff.AVCodec_get_hw_config(codec, i)
				if config == nil {
					t.Skipf("%v isn't decoded with %v", codec.Name(), typ)
				} else if config.DeviceType() == typ && config.Methods().Is(ff.AV_CODEC_HW_CONFIG_METHOD_HW_DEVICE_CTX) {
					format = config.PixFmt()
					break
				}
			}
			require.NoError(t, ctx.SetHWDeviceContext(device))
			require.NoError(t, ctx.SetHWFormat(format, false))
			ctx.SetExtraHWFrames(2)
		}, func(ctx *ff.AVCodecContext, frame *ff.AVFrame) {
			if frame.PixFmt() != format {
				t.Skipf("the %v device doesn't decode the sample", typ)
			}
			require.NotNil(t, frame.HWFramesContext())
			assert.Equal(t, ff.AVUtil_hwframe_ctx(frame.HWFramesContext()).Format(), frame.PixFmt())
			assert.False(t, ff.AVUtil_pix_fmt_is_hwaccel(ctx.SoftwarePixFmt()))

			memory := newFrame(t)
			require.NoError(t, ff.AVUtil_hwframe_transfer_data(memory, frame))
			assert.True(t, string(want[got]) == string(luma(memory)), "frame %d is the same as in software", got)
			got++
		})
		require.NoError(t, err)
		assert.Equal(t, max, got)
	})
}

// An encoder which takes frames which are on its device
func Test_hwencode(t *testing.T) {
	eachDevice(t, func(t *testing.T, typ ff.AVHWDeviceType, device *ff.AVBufferRef) {
		frames := newHWFrames(t, device, 640, 480, 20)
		format := ff.AVUtil_hwframe_ctx(frames).Format()

		var codec *ff.AVCodec
		var opaque uintptr
		for c := ff.AVCodec_iterate(&opaque); c != nil && codec == nil; c = ff.AVCodec_iterate(&opaque) {
			if c.IsEncoder() && c.ID() == ff.AV_CODEC_ID_H264 && slices.Contains(c.PixelFormats(), format) {
				codec = c
			}
		}
		if codec == nil {
			t.Skipf("no H.264 encoder takes %v frames", format)
		}

		ctx := ff.AVCodec_alloc_context(codec)
		defer ff.AVCodec_free_context(ctx)
		ctx.SetWidth(640)
		ctx.SetHeight(480)
		ctx.SetPixFmt(format)
		ctx.SetTimeBase(ff.AVUtil_rational(1, 25))
		ctx.SetBitRate(1000000)
		require.NoError(t, ctx.SetHWFramesContext(frames))
		require.NotNil(t, ctx.HWFramesContext())
		if err := ff.AVCodec_open(ctx, codec, nil); err != nil {
			t.Skipf("%v doesn't open: %v", codec.Name(), err)
		}

		packet := ff.AVCodec_packet_alloc()
		defer ff.AVCodec_packet_free(packet)
		var packets int
		receive := func() error {
			for {
				if err := ff.AVCodec_receive_packet(ctx, packet); err != nil {
					return err
				}
				assert.NotZero(t, packet.Size())
				ff.AVCodec_packet_unref(packet)
				packets++
			}
		}

		src := newNV12(t, 640, 480)
		for i := range 5 {
			hw := newFrame(t)
			require.NoError(t, ff.AVUtil_hwframe_get_buffer(frames, hw))
			require.NoError(t, ff.AVUtil_hwframe_transfer_data(hw, src))
			hw.SetPts(int64(i))
			require.NoError(t, ff.AVCodec_send_frame(ctx, hw))
			ff.AVUtil_frame_unref(hw) // Some devices have a fixed number of frames
			require.ErrorIs(t, receive(), syscall.EAGAIN)
		}
		require.NoError(t, ff.AVCodec_send_frame(ctx, nil))
		require.ErrorIs(t, receive(), io.EOF)
		assert.Equal(t, 5, packets)
	})
}
