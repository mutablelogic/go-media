package writer_test

import (
	"bytes"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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

// eachEncoder runs a test with each encoder which works with a device there is here
func eachEncoder(t *testing.T, fn func(*testing.T, *hardware.Device, string)) {
	t.Helper()
	found := false
	for _, info := range hardware.Devices() {
		device, err := hardware.Open(info.Type, info.Device)
		require.NoError(t, err)
		defer device.Close()
		var names []string
		for _, codec := range device.Codecs() {
			if codec.Encoder {
				names = append(names, codec.Name)
			}
		}
		for _, name := range names {
			found = true
			t.Run(info.Type.String()+info.Device+"/"+name, func(t *testing.T) { fn(t, device, name) })
		}
	}
	if !found {
		t.Skip("there's no encoder for a device here")
	}
}

// encodes returns a profile of an encoder, whose frames are 256x256
func encodes(t *testing.T, name string, options ...any) *profile.VideoProfile {
	t.Helper()
	p, err := profile.NewVideoProfile(name)
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionWidth, 256))
	require.NoError(t, p.Set(profile.OptionHeight, 256))
	require.NoError(t, p.Set(profile.OptionFrameRate, 25.0))
	for i := 0; i < len(options); i += 2 {
		require.NoError(t, p.Set(options[i].(string), options[i+1]))
	}
	return p
}

// source returns ten frames of a test picture, in memory
func source(t *testing.T, size string) []*frame.VideoFrame {
	t.Helper()
	var result []*frame.VideoFrame
	g := graph.New()
	defer g.Close()
	_, err := g.AddFrameTarget("out", func(f frame.Frame) error {
		ref, err := f.(*frame.VideoFrame).Download()
		if err != nil {
			return err
		}
		ref.SetStream(0)
		t.Cleanup(func() { ref.Close() })
		result = append(result, ref)
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size="+size+":rate=25:duration=0.4,format=yuv420p[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	require.Len(t, result, 10)
	return result
}

// assertEncoded checks that a file has the frames, near enough
func assertEncoded(t *testing.T, path string, want []*frame.VideoFrame) {
	t.Helper()
	target := ff.AVCodec_parameters_alloc()
	defer ff.AVCodec_parameters_free(target)
	target.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
	target.SetPixelFormat(ff.AV_PIX_FMT_YUV420P)
	target.SetWidth(256)
	target.SetHeight(256)
	luma := func(f frame.Frame) (result []byte) {
		r, err := writer.NewResampler(target, 0, ff.AVUtil_rational(1, 25))
		require.NoError(t, err)
		defer r.Close()
		require.NoError(t, r.Process(f, func(f frame.Frame) error {
			v := f.(*frame.VideoFrame)
			for y := range v.Height() {
				result = append(result, v.Bytes(0)[y*v.Linesize(0):][:v.Width()]...)
			}
			return nil
		}))
		return result
	}

	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	n := 0
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		require.Less(t, n, len(want))
		a, b := luma(want[n]), luma(f)
		require.Len(t, b, len(a))
		var sum float64
		for i := range a {
			d := float64(a[i]) - float64(b[i])
			sum += d * d
		}
		psnr := 99.0
		if sum > 0 {
			psnr = 10 * math.Log10(255*255*float64(len(a))/sum)
		}
		require.Greater(t, psnr, 25.0, "frame %d", n)
		n++
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(0))
	require.NoError(t, r.Decode(t.Context(), nil, decoder))
	assert.Equal(t, len(want), n)
}

// Frames are encoded on a device wherever they are, and whatever their size
func Test_EncoderHardware(t *testing.T) {
	frames, large := source(t, "256x256"), source(t, "512x512")
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		for _, test := range []struct {
			name   string
			frames []*frame.VideoFrame
			upload bool
		}{
			{"memory", frames, false},
			{"device", frames, true},
			{"larger", large, false},
			{"larger_on_device", large, true},
		} {
			t.Run(test.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "out.mkv")
				w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"),
					writer.WithProfile(0, encodes(t, name, profile.OptionVideoBitrate, 4000000)), writer.WithHardware(device))
				require.NoError(t, err)
				info, ok := w.Hardware(0)
				assert.True(t, ok)
				assert.Equal(t, device.Info(), info)
				for _, f := range test.frames {
					if test.upload {
						nv12 := convert(t, f, ff.AV_PIX_FMT_NV12)
						f, err = nv12.Upload(device)
						require.NoError(t, err)
						defer f.Close()
					}
					require.NoError(t, w.Encode(f))
				}
				require.NoError(t, w.Close())
				assertEncoded(t, path, test.frames)
			})
		}
	})
}

// convert returns a copy of a frame in another format
func convert(t *testing.T, f *frame.VideoFrame, format ff.AVPixelFormat) (result *frame.VideoFrame) {
	t.Helper()
	par := ff.AVCodec_parameters_alloc()
	defer ff.AVCodec_parameters_free(par)
	par.SetCodecType(ff.AVMEDIA_TYPE_VIDEO)
	par.SetPixelFormat(format)
	par.SetWidth(f.Width())
	par.SetHeight(f.Height())
	r, err := writer.NewResampler(par, 0, ff.AVUtil_rational(1, 25))
	require.NoError(t, err)
	defer r.Close()
	require.NoError(t, r.Process(f, func(f frame.Frame) (err error) {
		result, err = f.(*frame.VideoFrame).Download()
		return err
	}))
	t.Cleanup(func() { result.Close() })
	return result
}

// An encoder takes frames which are on its device, or in memory, and no others
func Test_EncoderHardware_Encoder(t *testing.T) {
	frames := source(t, "256x256")
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		packets, times := 0, []int64(nil)
		e, err := writer.NewEncoder(func(p *ff.AVPacket) error {
			if p != nil {
				packets++
				if p.StreamIndex() == 1 {
					times = append(times, p.Pts())
				}
			}
			return nil
		})
		require.NoError(t, err)
		defer e.Close()
		e.SetHardware(device)
		require.NoError(t, e.Add(0, encodes(t, name)))

		par, err := e.Par(0)
		require.NoError(t, err)
		defer ff.AVCodec_parameters_free(par)
		assert.Equal(t, ff.AV_PIX_FMT_NV12, par.PixelFormat())

		nv12 := convert(t, frames[0], ff.AV_PIX_FMT_NV12)
		nv12.SetPts(0)
		require.NoError(t, e.Encode(nv12))
		up, err := nv12.Upload(device)
		require.NoError(t, err)
		defer up.Close()
		up.SetPts(1)
		require.NoError(t, e.Encode(up))

		up.SetCrop(2, 2, 0, 0)
		assert.ErrorIs(t, e.Encode(up), gomedia.ErrBadParameter)
		up.SetCrop(0, 0, 16, 0)
		assert.ErrorIs(t, e.Encode(up), gomedia.ErrBadParameter)
		if device.Type() == hardware.VideoToolbox {
			// Its frames have a range, which isn't the encoder's
			full, err := nv12.Download()
			require.NoError(t, err)
			defer full.Close()
			full.SetColorRange(ff.AVCOL_RANGE_JPEG)
			up, err := full.Upload(device)
			require.NoError(t, err)
			defer up.Close()
			assert.ErrorIs(t, e.Encode(up), gomedia.ErrBadParameter)
		}
		small := source(t, "128x128")[0]
		assert.ErrorIs(t, e.Encode(small), gomedia.ErrBadParameter)

		// In the profile's format, yuv420p, which the device has in another order
		require.NoError(t, e.Flush(0))
		assert.Equal(t, 2, packets)
		require.NoError(t, e.Add(1, encodes(t, name)))
		for i, f := range frames[:3] {
			f.SetStream(1)
			f.SetPts(int64(i) + 100)
			f.SetTimeBase(ff.AVUtil_rational(0, 1)) // As it's in the encoder's
			require.NoError(t, e.Encode(f))
			f.SetStream(0)
			assert.Equal(t, int64(i)+100, f.Pts())
		}
		require.NoError(t, e.Flush(1))
		assert.Equal(t, 5, packets)
		assert.Equal(t, []int64{100, 101, 102}, times)
	})
}

// Video which is decoded on a device is encoded there, in the formats and ranges there are
func Test_EncoderHardware_Transcode(t *testing.T) {
	frames := source(t, "256x256")
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		for _, color := range []string{"tv", "pc"} {
			from, to := filepath.Join(t.TempDir(), "from.mkv"), filepath.Join(t.TempDir(), "to.mkv")
			w, err := writer.Create(t.Context(), from, profile.OutputWithName("matroska"),
				writer.WithProfile(0, encodes(t, "mpeg4", profile.OptionVideoBitrate, 8000000)))
			if slices.ContainsFunc(profile.ListCodecs(profile.CodecListRequest{}), func(c *profile.Codec) bool { return c.Name == "libx264" && c.IsEncoder }) {
				require.NoError(t, w.Close())
				w, err = writer.Create(t.Context(), from, profile.OutputWithName("matroska"),
					writer.WithProfile(0, encodes(t, "libx264", profile.OptionPixelFormat, "yuv420p", profile.OptionColorRange, color)))
			}
			require.NoError(t, err)
			for _, f := range frames {
				require.NoError(t, w.Encode(f))
			}
			require.NoError(t, w.Close())

			w, err = writer.Create(t.Context(), to, profile.OutputWithName("matroska"),
				writer.WithProfile(0, encodes(t, name, profile.OptionVideoBitrate, 4000000, profile.OptionColorRange, color)), writer.WithHardware(device))
			require.NoError(t, err)
			r, err := reader.Open(t.Context(), from)
			require.NoError(t, err)
			defer r.Close()
			decoder, err := reader.NewDecoder(w.Encode, reader.WithHardware(device), reader.WithExtraFrames(8))
			require.NoError(t, err)
			require.NoError(t, decoder.Add(0))
			require.NoError(t, r.Decode(t.Context(), nil, decoder))
			_, reason := decoder.Hardware(0)
			t.Log(color, reason)
			require.NoError(t, w.Close())
			assertEncoded(t, to, frames)
		}
	})
}

// A graph's frames are in memory, and its writer copies them to the device
func Test_EncoderHardware_Graph(t *testing.T) {
	frames := source(t, "256x256")
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		path := filepath.Join(t.TempDir(), "out.mkv")
		w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithHardware(device))
		require.NoError(t, err)
		p, err := profile.NewVideoProfile(name)
		require.NoError(t, err)
		require.NoError(t, p.Set(profile.OptionVideoBitrate, 4000000))
		g := graph.New()
		defer g.Close()
		_, err = g.AddTarget("out", w, graph.WithProfile(p))
		require.NoError(t, err)
		require.NoError(t, g.Parse("testsrc2=size=256x256:rate=25:duration=0.4[out:0]"))
		require.NoError(t, g.Run(t.Context()))
		assertEncoded(t, path, frames)
	})
}

// A graph with 10-bit frames is encoded as 10-bit, by an encoder which can
func Test_EncoderHardware_Graph_Depth(t *testing.T) {
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		codec := ff.AVCodec_find_encoder_by_name(name)
		if slices.ContainsFunc(codec.PixelFormats(), func(f ff.AVPixelFormat) bool { return !ff.AVUtil_pix_fmt_is_hwaccel(f) }) {
			t.Skip("FFmpeg chooses from the encoder's formats in memory")
		}
		want := map[string]int{"yuv420p": 8, "yuv420p10le": 8}
		for _, c := range device.Codecs() {
			if c.Name == name && slices.Contains(c.Formats, "p010le") {
				want["yuv420p10le"] = 10
			}
		}
		for format, depth := range want {
			path := filepath.Join(t.TempDir(), "out.mkv")
			w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithHardware(device))
			require.NoError(t, err)
			p, err := profile.NewVideoProfile(name)
			require.NoError(t, err)
			g := graph.New()
			defer g.Close()
			_, err = g.AddTarget("out", w, graph.WithProfile(p))
			require.NoError(t, err)
			require.NoError(t, g.Parse("testsrc2=size=256x256:rate=25:duration=0.4,format="+format+"[out:0]"))
			require.NoError(t, g.Run(t.Context()))

			r, err := reader.Open(t.Context(), path)
			require.NoError(t, err)
			defer r.Close()
			var got ff.AVPixelFormat
			d, err := reader.NewDecoder(func(f frame.Frame) error {
				got = f.(*frame.VideoFrame).PixFmt()
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, d.Add(0))
			require.NoError(t, r.Decode(t.Context(), nil, d))
			assert.Equal(t, depth == 10, strings.Contains(got.String(), "10"), "%v is %v", format, got)
		}
	})
}

// A software encoder doesn't use the device, and has the same output
func Test_EncoderHardware_Software(t *testing.T) {
	_, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"), writer.WithHardware(nil))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	devices := hardware.Devices()
	if len(devices) == 0 {
		t.Skip("there's no device here")
	}
	device, err := hardware.Open(devices[0].Type, devices[0].Device)
	require.NoError(t, err)
	defer device.Close()
	frames := source(t, "256x256")
	path := filepath.Join(t.TempDir(), "out.mkv")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"),
		writer.WithProfile(0, encodes(t, "mpeg4", profile.OptionPixelFormat, "yuv420p", profile.OptionVideoBitrate, 4000000)), writer.WithHardware(device))
	require.NoError(t, err)
	_, ok := w.Hardware(0)
	assert.False(t, ok)
	for _, f := range frames {
		require.NoError(t, w.Encode(f))
	}
	require.NoError(t, w.Close())
	assertEncoded(t, path, frames)
}
