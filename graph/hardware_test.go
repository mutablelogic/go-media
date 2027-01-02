package graph_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// eachDevice runs a test with each device which has a filter to scale with, and the name
// of its H.264 encoder, or empty when it hasn't one
func eachDevice(t *testing.T, fn func(t *testing.T, device *hardware.Device, scale, encoder string)) {
	t.Helper()
	found := false
	for _, info := range hardware.Devices() {
		suffix := info.Type.String()
		if info.Type == hardware.VideoToolbox {
			suffix = "vt"
		}
		if ff.AVFilter_get_by_name("scale_"+suffix) == nil {
			continue
		}
		device, err := hardware.Open(info.Type, info.Device)
		require.NoError(t, err)
		defer device.Close()
		encoder := ""
		for _, codec := range device.Codecs() {
			if codec.Encoder && codec.Codec == "h264" {
				encoder = codec.Name
			}
		}
		found = true
		t.Run(info.Type.String()+info.Device, func(t *testing.T) { fn(t, device, "scale_"+suffix, encoder) })
	}
	if !found {
		t.Skip("there's no device here with a filter to scale with")
	}
}

// hardwareRun runs a graph from the sample to a file with a device, and returns what its
// validation has for each link, as "from>to=format@device", and the file's frames' luma
func hardwareRun(t *testing.T, device *hardware.Device, text, codec string) ([]string, *schema.Validation, []float64) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "out.mkv")
	g := graph.New(graph.WithHardware(device))
	defer g.Close()
	r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
	require.NoError(t, err)
	_, err = g.AddSource("in", r)
	require.NoError(t, err)
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	p, err := profile.NewVideoProfile(codec)
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionVideoBitrate, 4000000))
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse(text))
	v, err := g.Validate()
	require.NoError(t, err, text)
	var links []string
	for _, l := range v.Links {
		at := func(f schema.Format) string {
			if f.Hardware != "" {
				return "device"
			}
			return "memory"
		}
		where := at(l.Format)
		if l.Converted != nil && at(*l.Converted) != where {
			where += ">" + at(*l.Converted)
		}
		links = append(links, where)
	}
	require.NoError(t, g.Run(t.Context()), text)
	return links, v, lumas(t, path)
}

// lumas returns the average luma of a quarter of each frame of a file
func lumas(t *testing.T, path string) []float64 {
	t.Helper()
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	var result []float64
	stream, _ := r.BestStream(profile.Video)
	d, err := reader.NewDecoder(func(f frame.Frame) error {
		v := f.(*frame.VideoFrame)
		sum := 0
		for y := range v.Height() / 2 {
			for _, b := range v.Bytes(0)[y*v.Linesize(0):][:v.Width()/2] {
				sum += int(b)
			}
		}
		result = append(result, float64(sum)/float64(v.Height()/2*(v.Width()/2)))
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, d.Add(stream))
	require.NoError(t, r.Decode(t.Context(), nil, d))
	return result
}

// Frames stay on the device where they can, and are copied where they can't, with the same
// pictures
func Test_Hardware_Run(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, encoder string) {
		want := lumas(t, "../etc/test/sample.mp4")
		small := scale + "=w=320:h=240"
		for _, test := range []struct {
			text, codec string
			links       []string
		}{
			{"[in:v]" + small + "[out:0]", encoder, []string{"device", "device"}},
			{"[in:v]fps=25," + small + ",setsar=1[out:0]", encoder, []string{"device", "device", "device", "device"}},
			{"[in:v]" + small + "[out:0]", "mpeg4", []string{"device", "device>memory"}},
			{"[in:v]hflip,hflip," + small + "[out:0]", encoder, []string{"memory", "memory", "memory>device", "device"}},
			{"[in:v]" + small + ",hflip,hflip[out:0]", encoder, []string{"device", "device>memory", "memory", "memory"}},
			{"[in:v]" + small + ",hflip,hflip," + small + "[out:0]", encoder, []string{"device", "device>memory", "memory", "memory>device", "device"}},
			{"[in:v]" + small + ",hwdownload,format=nv12,hflip,hflip[out:0]", encoder, []string{"device", "device", "memory", "memory", "memory", "memory"}},
			{"[in:v]format=nv12,hwupload," + small + "[out:0]", encoder, []string{"memory", "memory", "device", "device"}},
			{"[in:v]split[a][b];[a]nullsink;[b]" + small + "[out:0]", encoder, nil},
			{"[in:v]select='gte(scene,0)'," + small + "[out:0]", encoder, []string{"memory", "memory>device", "device"}},
		} {
			if test.codec == "" {
				continue
			}
			links, v, got := hardwareRun(t, device, test.text, test.codec)
			t.Log(test.text, test.codec, links, v.Profiles[0].Hardware, v.Profiles[0].Format.PixelFormat, len(got))
			if test.links != nil {
				assert.ElementsMatch(t, test.links, links, test.text)
			}
			require.InDelta(t, len(want), len(got), 1, test.text)
			for i := range min(len(want), len(got)) {
				if i%10 == 0 {
					assert.InDelta(t, want[i], got[i], 6, fmt.Sprint(test.text, " frame ", i))
				}
			}
		}
		if encoder != "" {
			// Without a filter
			links, _, got := hardwareRun(t, device, "[in:v]null[out:0]", encoder)
			assert.Equal(t, []string{"device", "device"}, links)
			assert.InDelta(t, len(want), len(got), 1)
		}
	})
}

// A function has frames in memory
func Test_Hardware_Function(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, _ string) {
		for range 2 {
			g := graph.New(graph.WithHardware(device))
			r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
			require.NoError(t, err)
			_, err = g.AddSource("in", r)
			require.NoError(t, err)
			n := 0
			_, err = g.AddFrameTarget("out", func(f frame.Frame) error {
				v := f.(*frame.VideoFrame)
				assert.False(t, v.IsHardware())
				assert.Equal(t, 160, v.Width())
				n++
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, g.Parse("[in:v]"+scale+"=w=160:h=120[out:0]"))
			require.NoError(t, g.Run(t.Context()))
			first := n
			assert.NotZero(t, first)

			// It can run again
			require.NoError(t, g.Run(t.Context()))
			assert.Equal(t, 2*first, n)
			require.NoError(t, g.Close())
		}
	})
}

// A filter needs a device of its own type
func Test_Hardware_Errors(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, _ string) {
		validate := func(filter string, opts ...graph.Opt) error {
			g := graph.New(opts...)
			defer g.Close()
			require.NoError(t, g.Parse("testsrc2=size=320x240:duration=0.2,"+filter+",nullsink"))
			_, err := g.Validate()
			return err
		}
		assert.ErrorContains(t, validate(scale+"=w=160:h=120"), "WithHardware")
		assert.NoError(t, validate(scale+"=w=160:h=120", graph.WithHardware(device)))
		for _, other := range []string{"scale_vaapi", "scale_qsv", "scale_vulkan", "scale_cuda"} {
			if other != scale && ff.AVFilter_get_by_name(other) != nil {
				assert.ErrorContains(t, validate(other+"=w=160:h=120", graph.WithHardware(device)), "the graph's device is "+device.Type().String())
			}
		}
		for _, other := range []string{"avgblur_opencl", "avgblur_vulkan"} {
			if other := ff.AVFilter_get_by_name(other); other != nil && !strings.HasSuffix(other.Name(), device.Type().String()) {
				to := strings.TrimPrefix(other.Name(), "avgblur_")
				if err := validate(scale+"=w=160:h=120,hwmap=derive_device="+to+","+other.Name(), graph.WithHardware(device)); err != nil {
					assert.NotContains(t, err.Error(), "the graph's device is") // The drivers may not
				}
			}
		}
		closed, err := hardware.Open(device.Type(), device.Info().Device)
		require.NoError(t, err)
		require.NoError(t, closed.Close())
		assert.Error(t, validate(scale+"=w=160:h=120", graph.WithHardware(closed)))
	})
}

// Every filter which is said to take frames on a device does, with each device
func Test_Hardware_Filters(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, _ string) {
		for _, filter := range graph.PlacelessFilters {
			if ff.AVFilter_get_by_name(filter) == nil || filter == "split" || filter == "segment" {
				continue
			}
			text := filter
			switch filter {
			case "metadata":
				text += "=add:key=a:value=b"
			case "sendcmd":
				text += "=c='0.1 nothing x y'"
			}
			g := graph.New(graph.WithHardware(device))
			n := 0
			_, err := g.AddFrameTarget("out", func(f frame.Frame) error { n++; return nil })
			require.NoError(t, err)
			require.NoError(t, g.Parse("testsrc2=size=320x240:duration=0.4,"+scale+"=w=160:h=120,"+text+","+scale+"=w=80:h=60[out:0]"), filter)
			v, err := g.Validate()
			if assert.NoError(t, err, filter) {
				for _, l := range v.Links[1:3] {
					assert.Equal(t, device.Type().String(), l.Format.Hardware, filter)
				}
				assert.NoError(t, g.Run(t.Context()), filter)
				assert.NotZero(t, n, filter)
			}
			require.NoError(t, g.Close())
		}
	})
}

// A source can be on the device for more than one target, such as for a picture of each
// size, and a target's writer can have been made with its streams
func Test_Hardware_Sizes(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, encoder string) {
		if encoder == "" {
			t.Skip("there's no encoder")
		}
		want := lumas(t, "../etc/test/sample.mp4")
		for _, text := range []string{
			"[in:v]split[a][b];[a]" + scale + "=w=320:h=240[large:0];[b]" + scale + "=w=160:h=128[small:0]",
			"[in:v]" + scale + "=w=320:h=240[large:0];[in:v]" + scale + "=w=160:h=128[small:0]",
		} {
			g := graph.New(graph.WithHardware(device))
			defer g.Close()
			r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
			require.NoError(t, err)
			_, err = g.AddSource("in", r)
			require.NoError(t, err)
			dir := t.TempDir()
			for name, size := range map[string][2]int{"large": {320, 240}, "small": {160, 128}} {
				p, err := profile.NewVideoProfile(encoder)
				require.NoError(t, err)
				require.NoError(t, p.Set(profile.OptionVideoBitrate, 2000000))
				opts := []writer.Opt{writer.WithHardware(device)}
				var target []graph.TargetOpt
				if name == "small" {
					index, _ := r.BestStream(profile.Video)
					rate := r.FrameRate(index)
					for option, value := range map[string]any{profile.OptionWidth: size[0], profile.OptionHeight: size[1],
						profile.OptionPixelFormat: "nv12", profile.OptionFrameRate: ff.AVUtil_rational_q2d(rate)} {
						require.NoError(t, p.Set(option, value))
					}
					opts = append(opts, writer.WithProfile(0, p))
				} else {
					target = append(target, graph.WithProfile(p))
				}
				w, err := writer.Create(t.Context(), filepath.Join(dir, name+".mkv"), profile.OutputWithName("matroska"), opts...)
				require.NoError(t, err)
				_, err = g.AddTarget(name, w, target...)
				require.NoError(t, err)
			}
			require.NoError(t, g.Parse(text))
			v, err := g.Validate()
			require.NoError(t, err)
			for _, l := range v.Links {
				assert.Equal(t, device.Type().String(), l.Format.Hardware, l.Link)
				if l.Converted != nil {
					assert.Equal(t, device.Type().String(), l.Converted.Hardware, l.Link)
				}
			}
			for _, p := range v.Profiles {
				assert.Equal(t, device.Type().String(), p.Hardware)
			}
			require.NoError(t, g.Run(t.Context()))
			for _, name := range []string{"large", "small"} {
				got := lumas(t, filepath.Join(dir, name+".mkv"))
				require.InDelta(t, len(want), len(got), 1, name)
				assert.InDelta(t, want[50], got[50], 6, name)
			}
		}
	})
}

// 10-bit video stays 10-bit, on the device or not
func Test_Hardware_Deep(t *testing.T) {
	if ff.AVCodec_find_encoder_by_name("libx265") == nil {
		t.Skip("there's no libx265")
	}
	path := filepath.Join(t.TempDir(), "deep.mkv")
	p, err := profile.NewVideoProfile("libx265")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionColorPrimaries, "bt2020"))
	require.NoError(t, p.Set(profile.OptionColorTransfer, "arib-std-b67"))
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=640x480:rate=25:duration=0.6,format=yuv420p10le[out:0]"))
	require.NoError(t, g.Run(t.Context()))

	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, _ string) {
		to := filepath.Join(t.TempDir(), "out.mkv")
		g := graph.New(graph.WithHardware(device))
		defer g.Close()
		r, err := reader.Open(t.Context(), path)
		require.NoError(t, err)
		_, err = g.AddSource("in", r)
		require.NoError(t, err)
		w, err := writer.Create(t.Context(), to, profile.OutputWithName("matroska"))
		require.NoError(t, err)
		p, err := profile.NewVideoProfile("hevc")
		require.NoError(t, err)
		require.NoError(t, p.Set(profile.OptionHardware, profile.HardwareAuto))
		_, err = g.AddTarget("out", w, graph.WithProfile(p))
		require.NoError(t, err)
		require.NoError(t, g.Parse("[in:v]"+scale+"=w=320:h=240[out:0]"))
		v, err := g.Validate()
		require.NoError(t, err)
		t.Log(v.Profiles[0].Codec, v.Profiles[0].Hardware, v.Profiles[0].Format, v.Links[0].Format.PixelFormat)
		assert.Contains(t, []string{"p010le", "yuv420p10le"}, v.Profiles[0].Format.PixelFormat)
		assert.Equal(t, "arib-std-b67", v.Profiles[0].Format.ColorTransfer)
		require.NoError(t, g.Run(t.Context()))
		got, err := reader.Open(t.Context(), to)
		require.NoError(t, err)
		defer got.Close()
		assert.Equal(t, ff.AV_PIX_FMT_YUV420P10LE, got.Streams()[0].Par().PixelFormat())
		assert.Len(t, lumas(t, to), 15)
	})
}

// A live source, and one which is turned upright, which isn't decoded on the device
func Test_Hardware_Sources(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, _ string) {
		for _, test := range []struct {
			path, where string
			opts        []graph.SourceOpt
			min         int
		}{
			{"../etc/test/sample.mp4", "device", []graph.SourceOpt{graph.WithLive()}, 1},
			{samplePath("rotated.mp4"), "memory", nil, 1},
			{samplePath("rotated.mp4"), "device", []graph.SourceOpt{graph.WithoutRotation()}, 1},
		} {
			g := graph.New(graph.WithHardware(device))
			defer g.Close()
			r, err := reader.Open(t.Context(), test.path)
			require.NoError(t, err)
			_, err = g.AddSource("in", r, test.opts...)
			require.NoError(t, err)
			count := 0
			_, err = g.AddFrameTarget("out", func(f frame.Frame) error {
				count++
				assert.False(t, f.(*frame.VideoFrame).IsHardware())
				return nil
			})
			require.NoError(t, err)
			require.NoError(t, g.Parse("[in:v]"+scale+"=w=160:h=128[out:0]"))
			v, err := g.Validate()
			require.NoError(t, err)
			require.Len(t, v.Links, 2)
			for _, l := range v.Links {
				if string(l.Link.From.Node) == "in" {
					assert.Equal(t, test.where == "device", l.Format.Hardware != "", "%s %+v", test.path, l)
				}
			}
			require.NoError(t, g.Run(t.Context()))
			assert.GreaterOrEqual(t, count, test.min, test.path)
		}
	})
}

// Frames which a decoder didn't have on the device, or in another format, are copied there
func Test_Hardware_Settle(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, _, _ string) {
		for _, format := range []ff.AVPixelFormat{ff.AV_PIX_FMT_NV12, ff.AV_PIX_FMT_YUV420P, ff.AV_PIX_FMT_YUV422P} {
			pool, err := device.FramesContext(ff.AV_PIX_FMT_NV12, 320, 240, 0)
			require.NoError(t, err)
			defer ff.AVUtil_buffer_unref(pool)
			var frames []*frame.VideoFrame
			for i := range 5 {
				f := newPicture(t, format, 320, 240, byte(50+40*i))
				defer f.Close()
				if i >= 2 {
					f.SetColorRange(ff.AVCOL_RANGE_MPEG) // It makes a new scaler
				}
				f.SetPts(int64(1000 + i))
				frames = append(frames, f)
			}
			require.NoError(t, graph.Settle(pool, ff.AVUtil_rational(1, 25), frames, func(i int, f *frame.VideoFrame) error {
				require.True(t, f.IsHardware())

				// Anything which was freed is used again, for something else
				for range 20 {
					par := ff.AVCodec_parameters_alloc()
					defer ff.AVCodec_parameters_free(par)
					par.SetCodecType(ff.AVMEDIA_TYPE_AUDIO)
					par.SetPixelFormat(ff.AVPixelFormat(100000))
				}
				assert.EqualValues(t, 1000+i, f.Pts(), format)
				got, err := f.DownloadAs(ff.AV_PIX_FMT_NV12)
				require.NoError(t, err)
				defer got.Close()
				assert.InDelta(t, 50+40*i, got.Bytes(0)[got.Linesize(0)*100+100], 1, format)
				return nil
			}))

			// One which is on the device is the same one, and another size is an error
			up, err := frames[0].UploadTo(pool)
			if format == ff.AV_PIX_FMT_NV12 {
				require.NoError(t, err)
				defer up.Close()
				require.NoError(t, graph.Settle(pool, ff.AVUtil_rational(1, 25), []*frame.VideoFrame{up}, func(_ int, f *frame.VideoFrame) error {
					assert.Same(t, up, f)
					return nil
				}))
			} else if err == nil {
				up.Close()
			}
			other := newPicture(t, format, 160, 120, 90)
			defer other.Close()
			assert.Error(t, graph.Settle(pool, ff.AVUtil_rational(1, 25), []*frame.VideoFrame{other}, func(int, *frame.VideoFrame) error { return nil }))
		}
	})
}

// newPicture returns a frame in memory which is one shade of gray
func newPicture(t *testing.T, format ff.AVPixelFormat, width, height int, luma byte) *frame.VideoFrame {
	t.Helper()
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	f.SetPixFmt(format)
	f.SetWidth(width)
	f.SetHeight(height)
	require.NoError(t, ff.AVUtil_frame_get_buffer(f.AVFrame, false))
	for plane := range ff.AVUtil_pix_fmt_count_planes(format) {
		value := byte(128)
		if plane == 0 {
			value = luma
		}
		data := f.Bytes(plane)
		for i := range data {
			data[i] = value
		}
	}
	return f
}

// Frames are in memory for an encoder which doesn't take the device's format, also when the
// graph has a filter with no inputs, whose frames' format is found first
func Test_Hardware_Generator(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, _, _ string) {
		found := false
		if device.Info().Software {
			t.Skip("it's slow")
		}
		for _, codec := range device.Codecs() {
			for _, format := range []ff.AVPixelFormat{ff.AV_PIX_FMT_P010LE, ff.AV_PIX_FMT_YUV444P} {
				if found || !codec.Encoder || !slices.Contains(codec.Formats, ff.AVUtil_get_pix_fmt_name(format)) {
					continue
				}
				video, err := profile.NewVideoProfile(codec.Name)
				require.NoError(t, err)
				if video.Set(profile.OptionPixelFormat, ff.AVUtil_get_pix_fmt_name(format)) != nil {
					continue
				}
				found = true
				g := graph.New(graph.WithHardware(device))
				defer g.Close()
				r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
				require.NoError(t, err)
				_, err = g.AddSource("in", r)
				require.NoError(t, err)
				path := filepath.Join(t.TempDir(), "out.mkv")
				w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
				require.NoError(t, err)
				audio, err := profile.NewAudioProfile("flac")
				require.NoError(t, err)
				_, err = g.AddTarget("out", w, graph.WithProfile(video), graph.WithProfile(audio))
				require.NoError(t, err)
				require.NoError(t, g.Parse("[in:v]trim=end_frame=20[out:0];anullsrc=duration=1[out:1]"))
				_, err = g.Validate()
				require.NoError(t, err)
				require.NoError(t, g.Run(t.Context()), codec.Name)
				assert.Len(t, lumas(t, path), 20)
			}
		}
		if !found {
			t.Skip("there's no encoder with another format")
		}
	})
}

// Frames can be mapped to another type of device and back
func Test_Hardware_Map(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, scale, encoder string) {
		if device.Type() != hardware.VAAPI || ff.AVFilter_get_by_name("hflip_vulkan") == nil {
			t.Skip("it's for VAAPI, with Vulkan's filters")
		}
		want := lumas(t, "../etc/test/sample.mp4")
		for _, text := range []string{
			"[in:v]" + scale + "=w=320:h=240,hwmap=derive_device=vulkan,hflip_vulkan,hflip_vulkan,hwmap=derive_device=vaapi:reverse=1[out:0]",
			"[in:v]hwmap=derive_device=vulkan,hflip_vulkan,hflip_vulkan,hwmap=derive_device=vaapi:reverse=1[out:0]",
		} {
			links, _, got := hardwareRun(t, device, text, encoder)
			assert.NotContains(t, links, "memory", text)
			require.InDelta(t, len(want), len(got), 1)
			assert.InDelta(t, want[50], got[50], 6)
		}
	})
}

// Filters for a device move the chroma samples, as those in memory do
func Test_Hardware_Location(t *testing.T) {
	eachDevice(t, func(t *testing.T, device *hardware.Device, _, _ string) {
		for filter, want := range map[string]string{
			"null": "left", "hflip_vulkan": "", "vflip_vulkan": "", "flip_vulkan": "", "transpose_vaapi": "", "transpose_vt": "",
			"scale_vulkan=w=160:h=120": "left", "scale_vaapi=w=160:h=120": "left", "scale_vaapi=w=160:h=120:out_chroma_location=center": "",
		} {
			name, _, _ := strings.Cut(filter, "=")
			if ff.AVFilter_get_by_name(name) == nil {
				continue
			} else if _, suffix, ok := strings.Cut(name, "_"); ok && suffix != device.Type().String() && !(suffix == "vt" && device.Type() == hardware.VideoToolbox) {
				continue
			}
			_, v, _ := hardwareRun(t, device, "[in:v]"+filter+"[out:0]", "mpeg4")
			assert.Equal(t, want, v.Profiles[0].Format.ChromaLocation, filter)
		}
	})
}
