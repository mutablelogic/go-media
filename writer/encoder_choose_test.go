package writer_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	hardware "github.com/mutablelogic/go-media/hardware"
	profile "github.com/mutablelogic/go-media/profile"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func chosenFrom(t *testing.T, data string) *profile.VideoProfile {
	t.Helper()
	var p profile.VideoProfile
	require.NoError(t, json.Unmarshal([]byte(data), &p))
	return &p
}

// The encoder is the first which opens, on a device or in software, and the writer's
// stream is then the one which was chosen
func Test_EncoderChoose(t *testing.T) {
	frames := source(t, "256x256")
	create := func(p *profile.VideoProfile, opts ...writer.Opt) (*profile.VideoProfile, error) {
		path := filepath.Join(t.TempDir(), "out.mkv")
		w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"), append(opts, writer.WithProfile(0, p))...)
		if err != nil {
			return nil, err
		}
		chosen := w.Streams()[0].(*profile.VideoProfile)
		got, reason := w.Chosen(0)
		require.Same(t, got, chosen)
		t.Log(chosen.Name, chosen.Hardware, chosen.Device, reason)
		info, onDevice := w.Hardware(0)
		assert.Equal(t, chosen.Hardware != profile.HardwareNone, onDevice)
		if onDevice {
			assert.Equal(t, chosen.Hardware, info.Type.String())
			assert.Equal(t, chosen.Device, info.Device)
		}
		for _, f := range frames {
			require.NoError(t, w.Encode(f))
		}
		require.NoError(t, w.Close())
		assertEncoded(t, path, frames)
		return chosen, nil
	}
	size := `"width":256,"height":256,"frame_rate":25,"pixel_format":"yuv420p","video_bitrate":4000000`

	// In software
	chosen, err := create(chosenFrom(t, `{"codec":"mpeg4","hardware":"auto",`+size+`}`))
	require.NoError(t, err)
	assert.Equal(t, "mpeg4", chosen.Name)
	assert.Equal(t, profile.HardwareNone, chosen.Hardware)
	_, err = create(chosenFrom(t, `{"codec":"mpeg4","hardware":"required",`+size+`}`))
	assert.ErrorIs(t, err, gomedia.ErrNotFound)

	// With whatever there is
	for _, name := range []string{"h264", "hevc"} {
		if name == "h264" && ff.AVCodec_find_encoder_by_name("libx264") == nil || name == "hevc" && ff.AVCodec_find_encoder_by_name("libx265") == nil {
			continue
		}
		auto, err := create(chosenFrom(t, `{"codec":"`+name+`","hardware":"auto",`+size+`}`))
		require.NoError(t, err)
		required, err := create(chosenFrom(t, `{"codec":"`+name+`","hardware":"required",`+size+`}`))
		if auto.Hardware == profile.HardwareNone {
			assert.ErrorIs(t, err, gomedia.ErrNotFound)
			continue
		}
		require.NoError(t, err)
		assert.Equal(t, auto.Name, required.Name)
		assert.Equal(t, auto.Device, required.Device)

		// An option which the encoder doesn't have is an error, rather than another encoder
		p := chosenFrom(t, `{"codec":"`+name+`","hardware":"auto",`+size+`,"options":{"`+auto.Name+`":{"nothing":1}}}`)
		_, err = create(p)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	}

	// On each device, by its type and name, and as the writer's
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		if name == "mjpeg_qsv" || name == "mjpeg_vaapi" {
			t.Skip("its range isn't the profile's")
		}
		codec := ff.AVCodec_find_encoder_by_name(name)
		info := device.Info()
		p := chosenFrom(t, `{"codec":"`+codec.ID().Name()+`","hardware":"`+info.Type.String()+`","device":"`+info.Device+`",`+size+`}`)
		if name == "prores_videotoolbox" {
			require.NoError(t, p.Set(profile.OptionVideoBitrate, nil))
		}
		chosen, err := create(p)
		require.NoError(t, err)
		assert.Equal(t, name, chosen.Name)
		assert.Equal(t, info.Device, chosen.Device)

		require.NoError(t, p.Set(profile.OptionDevice, nil))
		require.NoError(t, p.Set(profile.OptionHardware, profile.HardwareRequired))
		chosen, err = create(p, writer.WithHardware(device))
		require.NoError(t, err)
		assert.Equal(t, name, chosen.Name)
		assert.Equal(t, info.Device, chosen.Device)
	})
}

// A graph's target chooses its encoder, and its validation has which
func Test_EncoderChoose_Graph(t *testing.T) {
	frames := source(t, "256x256")
	run := func(t *testing.T, p *profile.VideoProfile, size string) (string, string, string) {
		path := filepath.Join(t.TempDir(), "out.mkv")
		w, err := writer.Create(t.Context(), path, profile.OutputWithName("matroska"))
		require.NoError(t, err)
		g := graph.New()
		defer g.Close()
		_, err = g.AddTarget("out", w, graph.WithProfile(p))
		require.NoError(t, err)
		require.NoError(t, g.Parse("testsrc2=size="+size+":rate=25:duration=0.4[out:0]"))
		v, err := g.Validate()
		require.NoError(t, err)
		require.Empty(t, v.Problems)
		require.Len(t, v.Profiles, 1)

		// The graph has the format of the encoder which was chosen in the end
		require.Len(t, v.Links, 1)
		format := v.Links[0].Format
		if v.Links[0].Converted != nil {
			format = *v.Links[0].Converted
		}
		assert.Equal(t, v.Profiles[0].Format.PixelFormat, format.PixelFormat)
		require.NoError(t, g.Run(t.Context()))
		if size == "256x256" {
			assertEncoded(t, path, frames)
		}
		target := v.Profiles[0]
		t.Log(size, target.Codec, target.Hardware, target.Device)
		return target.Codec, target.Hardware, target.Device
	}
	name, typ, _ := run(t, chosenFrom(t, `{"codec":"mpeg4","hardware":"auto","video_bitrate":4000000}`), "256x256")
	assert.Equal(t, []string{"mpeg4", "none"}, []string{name, typ})
	if ff.AVCodec_find_encoder_by_name("libx264") != nil {
		run(t, chosenFrom(t, `{"codec":"h264","hardware":"auto","video_bitrate":4000000}`), "256x256")

		// Devices have a smallest size, which isn't known until the graph's is
		run(t, chosenFrom(t, `{"codec":"h264","hardware":"auto"}`), "18x18")

		// Or a largest one
		run(t, chosenFrom(t, `{"codec":"h264","hardware":"auto"}`), "16000x32")

		// An option which the next encoder doesn't have is an error too
		p := chosenFrom(t, `{"codec":"h264","hardware":"auto","options":{"libx264":{"nothing":1}}}`)
		w, err := writer.Create(t.Context(), filepath.Join(t.TempDir(), "out.mkv"), profile.OutputWithName("matroska"))
		require.NoError(t, err)
		g := graph.New()
		defer g.Close()
		_, err = g.AddTarget("out", w, graph.WithProfile(p))
		require.NoError(t, err)
		require.NoError(t, g.Parse("testsrc2=size=16000x32:rate=25:duration=0.4[out:0]"))
		_, err = g.Validate()
		assert.ErrorContains(t, err, "nothing")
	}
	if ff.AVCodec_find_encoder_by_name("libx265") != nil {
		// It doesn't take NV12, which devices do
		name, _, _ := run(t, chosenFrom(t, `{"codec":"hevc","hardware":"auto"}`), "20000x64")
		assert.Equal(t, "libx265", name)
	}
	eachEncoder(t, func(t *testing.T, device *hardware.Device, name string) {
		info, codec := device.Info(), ff.AVCodec_find_encoder_by_name(name)
		if codec.ID().Name() == "mjpeg" {
			t.Skip("its range isn't the source's")
		}
		p := chosenFrom(t, `{"codec":"`+codec.ID().Name()+`","hardware":"`+info.Type.String()+`","device":"`+info.Device+`","video_bitrate":4000000}`)
		got, typ, which := run(t, p, "256x256")
		assert.Equal(t, []string{name, info.Type.String(), info.Device}, []string{got, typ, which})

		// The device's name isn't one of every type's
		require.NoError(t, p.Set(profile.OptionHardware, profile.HardwareAuto))
		got, typ, _ = run(t, p, "256x256")
		if info.Device != "" && slices.Contains(hardware.Preferred(), info.Type) {
			assert.NotEqual(t, profile.HardwareNone, typ)
		}

		// An option which the encoder doesn't have is an error, rather than another encoder
		p.Opts = json.RawMessage(`{"` + got + `":{"nothing":1}}`)
		w, err := writer.Create(t.Context(), filepath.Join(t.TempDir(), "out.mkv"), profile.OutputWithName("matroska"))
		require.NoError(t, err)
		g := graph.New()
		defer g.Close()
		_, err = g.AddTarget("out", w, graph.WithProfile(p))
		require.NoError(t, err)
		require.NoError(t, g.Parse("testsrc2=size=256x256:rate=25:duration=0.4[out:0]"))
		v, err := g.Validate()
		if err == nil {
			require.NotEmpty(t, v.Problems)
			t.Log(v.Problems)
		} else {
			assert.ErrorContains(t, err, "nothing")
		}
	})
}
