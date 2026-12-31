package graph_test

import (
	"bytes"
	"encoding/json"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

////////////////////////////////////////////////////////////////////////////////
// HELPERS

func videoProfile(t *testing.T, codec string, opts map[string]any) *profile.VideoProfile {
	t.Helper()
	p, err := profile.NewVideoProfile(codec)
	require.NoError(t, err)
	for name, value := range opts {
		require.NoError(t, p.Set(name, value))
	}
	return p
}

func audioProfile(t *testing.T, codec string, opts map[string]any) *profile.AudioProfile {
	t.Helper()
	p, err := profile.NewAudioProfile(codec)
	require.NoError(t, err)
	for name, value := range opts {
		require.NoError(t, p.Set(name, value))
	}
	return p
}

// addFile adds a target, "file", in place of "out", whose writer has no
// streams unless there are options for them
func addFile(t *testing.T, g *graph.Graph, format string, streams []writer.Opt, opts ...graph.TargetOpt) {
	t.Helper()
	if g.Node("out") != nil {
		require.NoError(t, g.Remove("out"))
	}
	w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName(format), streams...)
	require.NoError(t, err)
	_, err = g.AddTarget("file", w, opts...)
	require.NoError(t, err)
}

// profiles returns the profile of each target's pad
func profiles(t *testing.T, g *graph.Graph) map[string]schema.TargetProfile {
	t.Helper()
	v, err := g.Validate()
	require.NoError(t, err)
	result := make(map[string]schema.TargetProfile)
	for _, p := range v.Profiles {
		result[p.Pad.String()] = p
	}
	return result
}

////////////////////////////////////////////////////////////////////////////////
// WITHOUT A PROFILE

// AVI's default codecs are MPEG-4 and MP3, or AC-3 without LAME
func Test_Target_default(t *testing.T) {
	g := newGraph(t)
	addFile(t, g, "avi", nil)
	require.NoError(t, g.Parse("[cam:v]scale=64:48,setsar=4/3,fps=30000/1001,format=rgb24[file:0];[cam:a][file:2]"))
	got := profiles(t, g)
	require.Len(t, got, 2)

	video := got["file:0"]
	assert.Equal(t, "mpeg4", video.Codec)
	assert.Equal(t, schema.Format{
		Type: schema.MediaVideo, TimeBase: "1001/30000", Width: 64, Height: 48,
		PixelFormat: "yuv420p", SampleAspectRatio: "4/3", FrameRate: "30000/1001", ChromaLocation: "left",
	}, video.Format)
	audio := got["file:2"]
	assert.NotEmpty(t, audio.Codec)
	assert.NotZero(t, audio.Format.SampleRate)
	assert.NotEmpty(t, audio.Format.SampleFormat)
	assert.NotEmpty(t, audio.Format.ChannelLayout)

	// Each time it's what the graph produces, and it isn't kept
	require.NoError(t, g.Node("scale0").Set("w", "128"))
	assert.Equal(t, 128, profiles(t, g)["file:0"].Format.Width)

	// As JSON
	v, err := g.Validate()
	require.NoError(t, err)
	data, err := json.Marshal(v)
	require.NoError(t, err)
	var stored schema.Validation
	require.NoError(t, json.Unmarshal(data, &stored))
	assert.Equal(t, *v, stored)
}

// The graph converts audio to what the encoder takes
func Test_Target_convert(t *testing.T) {
	g := graph.New()
	defer g.Close()
	addFile(t, g, "matroska", nil, graph.WithProfile(audioProfile(t, "aac", nil)))
	require.NoError(t, g.Parse("sine=sample_rate=50000[file:0]"))
	v, err := g.Validate()
	require.NoError(t, err)
	require.Len(t, v.Links, 1)
	assert.Equal(t, 50000, v.Links[0].Format.SampleRate)
	require.NotNil(t, v.Links[0].Converted)
	assert.Equal(t, 48000, v.Links[0].Converted.SampleRate)
	assert.Equal(t, 48000, v.Profiles[0].Format.SampleRate)
	assert.Equal(t, "fltp", v.Profiles[0].Format.SampleFormat)
	assert.Equal(t, "mono", v.Profiles[0].Format.ChannelLayout)
}

func Test_Target_no_default(t *testing.T) {
	g := newGraph(t)
	addFile(t, g, "wav", nil)
	require.NoError(t, g.Parse("[cam:v][file:0]"))
	got := problems(t, g)
	require.Len(t, got, 1)
	assert.Equal(t, "file", got[0].Node)
	assert.Contains(t, got[0].Message, "wav has no default video codec")

	// A closed graph's writer, or one which wasn't made with an output
	g = newGraph(t)
	require.NoError(t, g.Remove("out"))
	_, err := g.AddTarget("file", new(writer.Writer))
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v][file:0]"))
	assert.Contains(t, problems(t, g)[0].Message, "the writer is closed")
}

////////////////////////////////////////////////////////////////////////////////
// WITH A CODEC

// What the profile sets is kept, the rest is the graph's, and the profile
// which was given isn't changed
func Test_Target_codec(t *testing.T) {
	g := newGraph(t)
	video := videoProfile(t, "mpeg4", map[string]any{profile.OptionVideoBitrate: uint64(500000)})
	audio := audioProfile(t, "aac", map[string]any{profile.OptionChannelLayout: "mono"})
	addFile(t, g, "mp4", nil, graph.WithProfile(video), graph.WithProfile(audio))
	require.NoError(t, g.Parse("[cam:v]scale=64:48,fps=10[file:0];[cam:a]aformat=channel_layouts=mono[file:1]"))
	got := profiles(t, g)
	assert.Equal(t, "mpeg4", got["file:0"].Codec)
	assert.EqualValues(t, 500000, got["file:0"].Bitrate)
	assert.Equal(t, "10/1", got["file:0"].Format.FrameRate)
	assert.Equal(t, "aac", got["file:1"].Codec)
	assert.Equal(t, "mono", got["file:1"].Format.ChannelLayout)
	assert.Nil(t, video.Width)
	assert.Nil(t, audio.SampleRate)

	// It was copied, so changing it doesn't change the target
	require.NoError(t, video.Set(profile.OptionWidth, uint64(999)))
	assert.Equal(t, 64, profiles(t, g)["file:0"].Format.Width)
}

func Test_Target_codec_errors(t *testing.T) {
	video := videoProfile(t, "mpeg4", nil)
	for name, opts := range map[string][]graph.TargetOpt{
		"nil":       {graph.WithProfile(nil)},
		"typed nil": {graph.WithProfile((*profile.VideoProfile)(nil))},
		"empty":     {graph.WithProfile(new(profile.AudioProfile))},
		"twice":     {graph.WithProfile(video), graph.WithProfile(video)},
	} {
		g := graph.New()
		w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("mp4"))
		require.NoError(t, err)
		_, err = g.AddTarget("file", w, opts...)
		assert.ErrorIs(t, err, gomedia.ErrBadParameter, name)
		assert.NoError(t, w.Close())
	}
	_, err := graph.New().AddTarget("file", create(t), graph.WithProfile(video))
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
}

func Test_Target_encoder(t *testing.T) {
	for name, test := range map[string]struct{ format, codec, text, want string }{
		"container": {"webm", "mpeg4", "[cam:v][file:0]", "webm can't have mpeg4"},
		"rate":      {"mpeg", "mpeg2video", "[cam:v]fps=7[file:0]", `mpeg2video doesn't encode 7 frames a second: add a "fps" filter`},
		"unknown":   {"mp4", "mpeg4", "[cam:v]setpts=PTS:strip_fps=1[file:0]", "the frame rate isn't known"},
		"size":      {"matroska", "mpeg4", "[cam:v]scale=9000:16[file:0]", "mpeg4: dimensions too large"},
	} {
		g := newGraph(t)
		addFile(t, g, test.format, nil, graph.WithProfile(videoProfile(t, test.codec, nil)))
		require.NoError(t, g.Parse(test.text), name)
		got := problems(t, g)
		assert.Equal(t, "file", got[0].Node, name)
		assert.Contains(t, got[0].Message, test.want, name)
	}
}

////////////////////////////////////////////////////////////////////////////////
// WITH PROFILES

func Test_Target_check(t *testing.T) {
	g := newGraph(t)
	addFile(t, g, "matroska", []writer.Opt{
		writer.WithProfile(0, videoProfile(t, "mpeg4", map[string]any{
			profile.OptionWidth: uint64(64), profile.OptionHeight: uint64(48),
			profile.OptionFrameRate: 29.97, profile.OptionPixelFormat: "yuv420p",
		})),
		writer.WithProfile(1, audioProfile(t, "aac", map[string]any{
			profile.OptionSampleRate: uint64(16000), profile.OptionChannelLayout: "mono", profile.OptionSampleFormat: "fltp",
		})),
	})
	require.NoError(t, g.Parse("[cam:v]scale@size=32:24,fps@rate=5,format=rgb24[file:0];[cam:a]aresample@hz=8000,aformat@layout=channel_layouts=stereo[file:1]"))
	got := problems(t, g)
	require.Len(t, got, 4)
	for i, want := range []string{
		`video input 0: the graph produces 32x24, and the profile is 64x48: add a "scale" filter`,
		`video input 0: the graph produces 5 frames a second, and the profile is 29.97 frames a second: add a "fps" filter`,
		`audio input 1: the graph produces 8000 Hz, and the profile is 16000 Hz: add an "aresample" filter`,
		`audio input 1: the graph produces stereo, and the profile is mono: add an "aformat" filter`,
	} {
		assert.Equal(t, schema.Problem{Node: "file", Message: want}, got[i])
	}

	// Made to match, and the pixel format is converted
	require.NoError(t, g.Node("size").SetOptions(schema.Opt("w", "64"), schema.Opt("h", "48")))
	require.NoError(t, g.Node("rate").Set("fps", "30000/1001"))
	require.NoError(t, g.Node("hz").Set("sample_rate", "16000"))
	require.NoError(t, g.Node("layout").Set("channel_layouts", "mono"))
	links := validate(t, g)
	assert.Equal(t, "rgb24", links["file:0"].Format.PixelFormat)
	require.NotNil(t, links["file:0"].Converted)
	assert.Equal(t, "yuv420p", links["file:0"].Converted.PixelFormat)
	assert.Equal(t, "2997/100", profiles(t, g)["file:0"].Format.FrameRate)
}

// A layout which has a map of its channels, which a copy of a profile has its
// own of
func Test_Target_custom_layout(t *testing.T) {
	const layout = "2 channels (FR+FL)"
	audio := audioProfile(t, "pcm_s16le", map[string]any{profile.OptionChannelLayout: layout})
	for range 20 {
		g := graph.New()
		addFile(t, g, "wav", nil, graph.WithProfile(audio))
		require.NoError(t, g.Parse("sine,aformat@to=channel_layouts='"+layout+"'[file:0]"))
		for range 5 {
			assert.Equal(t, layout, profiles(t, g)["file:0"].Format.ChannelLayout)
		}
		require.NoError(t, g.Node("to").Set("channel_layouts", "stereo"))
		assert.Contains(t, problems(t, g)[0].Message, layout)
		require.NoError(t, g.Close())
	}
	require.NoError(t, audio.Set(profile.OptionSampleRate, uint64(8000)))

	// From the graph
	g := graph.New()
	defer g.Close()
	addFile(t, g, "wav", nil)
	require.NoError(t, g.Parse("sine,aformat=channel_layouts='"+layout+"'[file:0]"))
	for range 20 {
		assert.Equal(t, layout, profiles(t, g)["file:0"].Format.ChannelLayout)
	}
}

// A reader's profiles are for copying its streams, not for encoding them
func Test_Target_copied_streams(t *testing.T) {
	r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
	require.NoError(t, err)
	defer r.Close()
	var opts []writer.Opt
	for stream, p := range r.Streams() {
		opts = append(opts, writer.WithProfile(stream, p))
	}
	w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("mpegts"), opts...)
	require.NoError(t, err)
	defer w.Close()
	g := graph.New()
	defer g.Close()
	_, err = g.AddSource("in", r)
	require.NoError(t, err)
	file, err := g.AddTarget("file", w)
	require.NoError(t, err)
	inputs, _ := file.Pads()
	for _, pad := range inputs {
		filter := "null"
		if pad.Type == schema.MediaAudio {
			filter = "anull"
		}
		require.NoError(t, g.Parse("[in:"+pad.Pad.Pad+"]"+filter+"["+pad.Pad.String()+"]"))
	}
	v, err := g.Validate()
	require.ErrorIs(t, err, gomedia.ErrBadParameter)
	require.Len(t, v.Problems, 2)
	for _, problem := range v.Problems {
		assert.Contains(t, problem.Message, "the writer copies the stream")
	}
}

func Test_Target_closed(t *testing.T) {
	for name, streams := range map[string][]writer.Opt{
		"streams":    {writer.WithProfile(0, videoProfile(t, "mpeg4", map[string]any{profile.OptionPixelFormat: "yuv420p", profile.OptionWidth: uint64(64), profile.OptionHeight: uint64(48), profile.OptionFrameRate: 25.0}))},
		"no streams": nil,
	} {
		t.Run(name, func(t *testing.T) {
			g := newGraph(t)
			require.NoError(t, g.Remove("out"))
			w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"), streams...)
			require.NoError(t, err)
			_, err = g.AddTarget("file", w)
			require.NoError(t, err)
			require.NoError(t, g.Parse("[cam:v]scale=64:48[file:0]"))
			validate(t, g)
			require.NoError(t, w.Close())
			assert.True(t, w.Closed())
			assert.Equal(t, []schema.Problem{
				{Node: "file", Message: "the writer is closed: remove the target, and add one with another writer"},
			}, problems(t, g))
		})
	}
}
