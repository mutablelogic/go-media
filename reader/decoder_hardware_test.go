package reader_test

import (
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// clip is a second of video
func clip(t *testing.T, encoder, format string) string {
	t.Helper()
	p, err := profile.NewVideoProfile(encoder)
	if err != nil {
		t.Skip(err)
	}
	require.NoError(t, p.Set(profile.OptionKeyframeInterval, 10))
	path := filepath.Join(t.TempDir(), "clip.mkv")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=320x256:rate=25:duration=1,format="+format+"[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	return path
}

// picture is a decoded frame
type picture struct {
	at       time.Duration
	hardware bool
	format   ff.AVPixelFormat
	luma     []byte
}

// pictures decodes a file, and returns its frames, and its decoder
func pictures(t *testing.T, path string, opts ...reader.DecoderOpt) ([]picture, *reader.Decoder, error) {
	t.Helper()
	var result []picture
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		video := f.(*frame.VideoFrame)
		p := picture{hardware: video.IsHardware(), format: video.PixFmt()}
		p.at, _ = video.Time()
		memory, err := video.Download()
		if err != nil {
			return err
		}
		defer memory.Close()
		width := memory.Width()
		if format := memory.PixFmt(); format == ff.AV_PIX_FMT_YUV420P10LE || format == ff.AV_PIX_FMT_P010LE {
			width *= 2
		}
		for y := range memory.Height() {
			p.luma = append(p.luma, memory.Bytes(0)[y*memory.Linesize(0):][:width]...)
		}
		if memory.PixFmt() == ff.AV_PIX_FMT_P010LE {
			// Its ten bits are the high ones
			for i := 0; i < len(p.luma); i += 2 {
				v := (uint16(p.luma[i]) | uint16(p.luma[i+1])<<8) >> 6
				p.luma[i], p.luma[i+1] = byte(v), byte(v>>8)
			}
		}
		result = append(result, p)
		return nil
	}, opts...)
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	err = r.Decode(t.Context(), nil, decoder)
	return result, decoder, err
}

// assertSame checks that frames have the same times and pixels
func assertSame(t *testing.T, want, got []picture) {
	t.Helper()
	require.Len(t, got, len(want))
	for i := range want {
		require.Equal(t, want[i].at, got[i].at, "frame %d", i)
		require.True(t, string(want[i].luma) == string(got[i].luma), "frame %d has other pixels", i)
	}
}

// Every device either decodes each clip, or software does instead, to the same frames
func Test_DecoderHardware(t *testing.T) {
	type device struct {
		name string
		info *hardware.Info
	}
	devices := []device{{name: "default"}}
	for _, info := range hardware.Devices() {
		devices = append(devices, device{info.Type.String() + info.Device, &info})
	}
	for _, test := range []struct{ name, encoder, format string }{
		{"h264", "libx264", "yuv420p"},
		{"h264_444", "libx264", "yuv444p"}, // Which few devices can decode
		{"hevc", "libx265", "yuv420p"},
		{"hevc_10", "libx265", "yuv420p10le"},
		{"av1", "libsvtav1", "yuv420p"}, // Whose software decoder is another one
		{"mpeg4", "mpeg4", "yuv420p"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := clip(t, test.encoder, test.format)
			want, decoder, err := pictures(t, path)
			require.NoError(t, err)
			require.Len(t, want, 25)
			_, err = decoder.Hardware(0)
			assert.ErrorIs(t, err, gomedia.ErrNotImplemented)

			for _, d := range devices {
				t.Run(d.name, func(t *testing.T) {
					var device *hardware.Device
					if d.info != nil {
						var err error
						device, err = hardware.Open(d.info.Type, d.info.Device)
						require.NoError(t, err)
						defer device.Close()
					}

					got, decoder, err := pictures(t, path, reader.WithHardware(device), reader.WithExtraFrames(2))
					require.NoError(t, err)
					assertSame(t, want, got)
					info, reason := decoder.Hardware(0)
					t.Log(info.Type, reason)
					for _, p := range got {
						assert.Equal(t, reason == nil, p.hardware)
					}
					if d.info != nil && reason == nil {
						assert.Equal(t, *d.info, info)
					}

					// In memory
					got, decoder, err = pictures(t, path, reader.WithHardware(device), reader.WithDownload())
					require.NoError(t, err)
					assertSame(t, want, got)
					for _, p := range got {
						assert.False(t, p.hardware)
					}
					_, err = decoder.Hardware(0)
					assert.Equal(t, reason == nil, err == nil)

					// Or not at all
					got, _, err = pictures(t, path, reader.WithHardware(device), reader.WithRequired())
					if reason == nil {
						require.NoError(t, err)
						assertSame(t, want, got)
					} else {
						assert.Empty(t, got)
						require.Error(t, err)
						assert.True(t, isReason(err), err)
						assert.True(t, isReason(reason), reason)
					}
				})
			}
		})
	}
}

// AV1's decoder on a device has other options than software's, and a stream which may be
// decoded with either can have those of both
func Test_DecoderHardware_DecoderOptions(t *testing.T) {
	if ff.AVCodec_find_decoder_by_name("libdav1d") == nil {
		t.Skip("there's no dav1d")
	}
	path := clip(t, "libsvtav1", "yuv420p")
	for _, test := range []struct {
		hardware bool
		option   string
		ok       bool
	}{
		{false, "max_frame_delay=1", true},
		{false, "operating_point=0", false},
		{true, "max_frame_delay=1", true},
		{true, "operating_point=0", true},
		{true, "max_frame_delays=1", false},
	} {
		var opts []reader.DecoderOpt
		if test.hardware {
			opts = append(opts, reader.WithHardware(nil))
		}
		n := 0
		decoder, err := reader.NewDecoder(func(frame.Frame) error { n++; return nil }, opts...)
		require.NoError(t, err)
		require.NoError(t, decoder.Add(0, test.option))
		r, err := reader.Open(t.Context(), path)
		require.NoError(t, err)
		defer r.Close()
		if err := r.Decode(t.Context(), nil, decoder); test.ok {
			assert.NoError(t, err, test)
			assert.Equal(t, 25, n, test)
		} else {
			assert.ErrorIs(t, err, gomedia.ErrBadParameter, test)
		}
	}
}

// Only the streams which are given are decoded on a device, and it's an error when that's closed
func Test_DecoderHardware_Options(t *testing.T) {
	fn := func(frame.Frame) error { return io.EOF }
	_, err := reader.NewDecoder(fn, reader.WithRequired())
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	_, err = reader.NewDecoder(fn, reader.WithExtraFrames(-1))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)

	decoder, err := reader.NewDecoder(fn, reader.WithHardware(nil, 1))
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	require.NoError(t, decoder.Add(1))
	_, err = decoder.Hardware(0)
	assert.ErrorIs(t, err, gomedia.ErrNotImplemented)
	_, err = decoder.Hardware(1)
	assert.ErrorIs(t, err, gomedia.ErrNotFound)

	path := clip(t, "mpeg4", "yuv420p")
	_, _, err = pictures(t, path, reader.WithHardware(nil, 1), reader.WithRequired())
	assert.NoError(t, err, "it isn't for stream 0")

	devices := hardware.Devices()
	if len(devices) == 0 {
		t.Skip("there's no device here")
	}
	device, err := hardware.Open(devices[0].Type, devices[0].Device)
	require.NoError(t, err)
	require.NoError(t, device.Close())
	_, _, err = pictures(t, path, reader.WithHardware(device))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}

// isReason returns whether an error is one of those for a stream which a device can't decode
func isReason(err error) bool {
	return errors.Is(err, gomedia.ErrNotImplemented) || errors.Is(err, gomedia.ErrNotFound)
}
