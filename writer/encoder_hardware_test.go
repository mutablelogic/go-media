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
	return sourceOf(t, size, "yuv420p")
}

// sourceOf is source, in a pixel format
func sourceOf(t *testing.T, size, format string) []*frame.VideoFrame {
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
	require.NoError(t, g.Parse("testsrc2=size="+size+":rate=25:duration=0.4,format="+format+"[out:0]"))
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
		want := 2
		if e.Fixed(0) {
			// Such as QSV's with an older runtime
			assert.ErrorIs(t, e.Encode(up), gomedia.ErrBadParameter)
			want = 1
		} else {
			require.NoError(t, e.Encode(up))
		}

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
		assert.Equal(t, want, packets)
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
		assert.Equal(t, want+3, packets)
		assert.Equal(t, []int64{100, 101, 102}, times)
	})
}

// Video which is decoded on a device is encoded there, in the formats and ranges there are
func Test_EncoderHardware_Transcode(t *testing.T) {
	frames := source(t, "256x256")
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		for _, color := range []string{"tv", "pc"} {
			from, to := filepath.Join(t.TempDir(), "from.mkv"), filepath.Join(t.TempDir(), "to.mkv")
			p := encodes(t, "mpeg4", profile.OptionVideoBitrate, 8000000)
			if ff.AVCodec_find_encoder_by_name("libx264") != nil {
				p = encodes(t, "libx264", profile.OptionPixelFormat, "yuv420p", profile.OptionColorRange, color)
			}
			w, err := writer.Create(t.Context(), from, profile.OutputWithName("matroska"), writer.WithProfile(0, p))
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

// A graph's frames keep their depth and color, when the encoder can on the device
func Test_EncoderHardware_Graph_Formats(t *testing.T) {
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		e, err := writer.NewEncoder(func(*ff.AVPacket) error { return nil })
		require.NoError(t, err)
		defer e.Close()
		e.SetHardware(device)
		p, err := profile.NewVideoProfile(name)
		require.NoError(t, err)
		takes, err := e.PixelFormats(p)
		require.NoError(t, err)
		require.NotEmpty(t, takes)
		t.Log(takes)

		// What it's encoded as, when the encoder takes one of the formats
		for source, want := range map[string]struct {
			formats []ff.AVPixelFormat
			has     []string
		}{
			"yuv420p10le": {[]ff.AVPixelFormat{ff.AV_PIX_FMT_P010LE}, []string{"10le"}},
			"yuv444p":     {[]ff.AVPixelFormat{ff.AV_PIX_FMT_YUV444P}, []string{"444"}},
			"yuv444p10le": {[]ff.AVPixelFormat{ff.AV_PIX_FMT_YUV444P10LE}, []string{"444p10le"}},
			"yuv420p":     {nil, nil},
			"rgb24":       {[]ff.AVPixelFormat{ff.AV_PIX_FMT_GBRP10LE}, []string{"gbr"}},
		} {
			path := filepath.Join(t.TempDir(), "out.mkv")
			w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithHardware(device))
			require.NoError(t, err)
			g := graph.New()
			defer g.Close()
			_, err = g.AddTarget("out", w, graph.WithProfile(p))
			require.NoError(t, err)
			require.NoError(t, g.Parse("testsrc2=size=256x256:rate=25:duration=0.2,format="+source+"[out:0]"))
			require.NoError(t, g.Run(t.Context()), source)

			r, err := reader.Open(t.Context(), path)
			require.NoError(t, err)
			defer r.Close()
			var got string
			d, err := reader.NewDecoder(func(f frame.Frame) error {
				got = f.(*frame.VideoFrame).PixFmt().String()
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, d.Add(0))
			require.NoError(t, r.Decode(t.Context(), nil, d))
			t.Log(source, "is", got)
			assert.NotEmpty(t, got, "%v has no pictures", source)
			if slices.ContainsFunc(want.formats, func(f ff.AVPixelFormat) bool { return slices.Contains(takes, f) }) {
				assert.True(t, slices.ContainsFunc(want.has, func(s string) bool { return strings.Contains(got, s) }), "%v is %v", source, got)
			}
		}
	})
}

// A profile with no codec has no formats
func Test_EncoderHardware_PixelFormats_Errors(t *testing.T) {
	e, err := writer.NewEncoder(func(*ff.AVPacket) error { return nil })
	require.NoError(t, err)
	defer e.Close()
	for _, p := range []*profile.VideoProfile{nil, {}} {
		_, err := e.PixelFormats(p)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	}
}

// FFV1 is lossless with each of the formats it's said to take
func Test_EncoderHardware_Lossless(t *testing.T) {
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		if name != "ffv1_vulkan" {
			t.Skip("it's not lossless")
		}
		e, err := writer.NewEncoder(func(*ff.AVPacket) error { return nil })
		require.NoError(t, err)
		defer e.Close()
		e.SetHardware(device)
		p, err := profile.NewVideoProfile(name)
		require.NoError(t, err)
		formats, err := e.PixelFormats(p)
		require.NoError(t, err)

		// The samples of each plane, without the padding
		samples := func(f *frame.VideoFrame) (result []byte) {
			for plane := range ff.AVUtil_pix_fmt_count_planes(f.PixFmt()) {
				format, width, height := f.PixFmt().String(), f.Width(), f.Height()
				if plane > 0 && (strings.Contains(format, "420") || strings.Contains(format, "422")) {
					width /= 2
				}
				if plane > 0 && strings.Contains(format, "420") {
					height /= 2
				}
				if strings.HasSuffix(format, "10le") {
					width *= 2
				}
				for y := range height {
					result = append(result, f.Bytes(plane)[y*f.Linesize(plane):][:width]...)
				}
			}
			return result
		}
		for _, format := range formats {
			if format == ff.AV_PIX_FMT_NV12 {
				format = ff.AV_PIX_FMT_YUV420P // As it's decoded
			}
			frames := sourceOf(t, "256x256", format.String())
			path := filepath.Join(t.TempDir(), "out.mkv")
			w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), writer.WithHardware(device),
				writer.WithProfile(0, encodes(t, name, profile.OptionPixelFormat, format.String())))
			require.NoError(t, err, format)
			for _, f := range frames {
				require.NoError(t, w.Encode(f))
			}
			require.NoError(t, w.Close())

			r, err := reader.Open(t.Context(), path)
			require.NoError(t, err)
			defer r.Close()
			n := 0
			d, err := reader.NewDecoder(func(f frame.Frame) error {
				got := f.(*frame.VideoFrame)
				require.Equal(t, format, got.PixFmt())
				require.Less(t, n, len(frames))
				assert.True(t, bytes.Equal(samples(frames[n]), samples(got)), "%v: frame %d isn't the same", format, n)
				n++
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, d.Add(0))
			require.NoError(t, r.Decode(t.Context(), nil, d))
			assert.Equal(t, len(frames), n, format)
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
