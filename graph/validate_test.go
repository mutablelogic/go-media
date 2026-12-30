package graph_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

////////////////////////////////////////////////////////////////////////////////
// HELPERS

// validate returns the format of each link, by its input pad
func validate(t *testing.T, g *graph.Graph) map[string]schema.LinkFormat {
	t.Helper()
	v, err := g.Validate()
	require.NoError(t, err)
	require.Empty(t, v.Problems)
	require.Len(t, v.Links, len(links(g)))
	result := make(map[string]schema.LinkFormat)
	for _, link := range v.Links {
		result[link.To.String()] = link
	}
	return result
}

func problems(t *testing.T, g *graph.Graph) []schema.Problem {
	t.Helper()
	v, err := g.Validate()
	require.ErrorIs(t, err, gomedia.ErrBadParameter)
	require.NotNil(t, v)
	assert.Empty(t, v.Links)
	for _, problem := range v.Problems {
		assert.ErrorContains(t, err, problem.String())
	}
	return v.Problems
}

////////////////////////////////////////////////////////////////////////////////
// FORMATS

func Test_Validate(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]scale@small=320:240,setsar=1,format@rgb=rgb24[out:0];[cam:a]aresample@rate=16000,aformat@mono=s16:channel_layouts=mono[out:1]"))
	got := validate(t, g)

	in := got["small:0"].Format
	assert.Equal(t, schema.MediaVideo, in.Type)
	assert.Equal(t, "yuv420p", in.PixelFormat)
	assert.NotZero(t, in.Width)
	assert.NotEmpty(t, in.TimeBase)
	assert.Empty(t, in.SampleFormat)

	out := got["out:0"].Format
	assert.Equal(t, 320, out.Width)
	assert.Equal(t, 240, out.Height)
	assert.Equal(t, "rgb24", out.PixelFormat)
	assert.Equal(t, "1/1", out.SampleAspectRatio)
	assert.NotEmpty(t, out.FrameRate)

	audio := got["out:1"].Format
	assert.Equal(t, schema.MediaAudio, audio.Type)
	assert.Equal(t, 16000, audio.SampleRate)
	assert.Equal(t, "s16", audio.SampleFormat)
	assert.Equal(t, "mono", audio.ChannelLayout)
	assert.Equal(t, "1/16000", audio.TimeBase)
	assert.Zero(t, audio.Width)

	// It can be validated again, and changed
	assert.Equal(t, got, validate(t, g))
	require.NoError(t, g.Node("small").Set("w", "640"))
	assert.Equal(t, 640, validate(t, g)["out:0"].Format.Width)

	// As JSON, with its link
	v, err := g.Validate()
	require.NoError(t, err)
	data, err := json.Marshal(v)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"to":"small:0","format":{"type":"video"`)
	var stored schema.Validation
	require.NoError(t, json.Unmarshal(data, &stored))
	assert.Equal(t, *v, stored)
}

// FFmpeg adds a filter to convert between formats
func Test_Validate_converted(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]null[out:0];color=size=64x48,format=rgb24,setpts,format@yuv=yuv420p[out:1]"))
	got := validate(t, g)
	assert.Nil(t, got["out:0"].Converted)
	assert.Equal(t, "rgb24", got["yuv:0"].Format.PixelFormat)
	require.NotNil(t, got["yuv:0"].Converted)
	assert.Equal(t, "yuv420p", got["yuv:0"].Converted.PixelFormat)
}

// A source's pad with more than one link, and its pads without a filter
func Test_Validate_split(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]scale=64:48[out:0];[cam:v]scale=32:24[out:1];[cam:v][out:2];[cam:a][out:3];[cam:a][out:4]"))
	got := validate(t, g)
	assert.Equal(t, 64, got["out:0"].Format.Width)
	assert.Equal(t, 32, got["out:1"].Format.Width)
	assert.Equal(t, got["scale0:0"].Format.Width, got["out:2"].Format.Width)
	assert.Equal(t, got["out:3"].Format, got["out:4"].Format)
}

// A graph without a source or a target, and a WAV file, whose channels have
// no layout
func Test_Validate_sources(t *testing.T) {
	g := graph.New()
	defer g.Close()
	require.NoError(t, g.Parse("testsrc2=size=64x48:rate=5,nullsink;sine,anullsink"))
	assert.Equal(t, 64, validate(t, g)["nullsink0:0"].Format.Width)

	_, err := g.AddSource("wav", open(t, "jfk.wav"))
	require.NoError(t, err)
	require.NoError(t, g.Parse("[wav:a]anullsink@end"))
	assert.Equal(t, "mono", validate(t, g)["end:0"].Format.ChannelLayout)
}

////////////////////////////////////////////////////////////////////////////////
// PROBLEMS

func Test_Validate_unlinked(t *testing.T) {
	g := graph.New()
	defer g.Close()
	assert.Equal(t, []schema.Problem{{Message: "the graph has no target"}}, problems(t, g))

	_, err := g.AddFrameTarget("out", discard)
	require.NoError(t, err)
	_, err = g.AddTarget("file", create(t))
	require.NoError(t, err)
	require.NoError(t, g.Parse("overlay@over;asplit@s"))
	assert.Equal(t, []schema.Problem{
		{Node: "out", Message: "nothing is linked to the target"},
		{Node: "file", Message: "audio input 1 isn't linked"},
		{Node: "over", Message: `video output 0 isn't linked: link it to "nullsink" when it isn't used`},
		{Node: "over", Message: "video input 0 isn't linked"},
		{Node: "over", Message: "video input 1 isn't linked"},
		{Node: "s", Message: `audio output 0 isn't linked: link it to "anullsink" when it isn't used`},
		{Node: "s", Message: `audio output 1 isn't linked: link it to "anullsink" when it isn't used`},
		{Node: "s", Message: "audio input 0 isn't linked"},
	}, problems(t, g))
}

// What FFmpeg logs is the problem, and the node's
func Test_Validate_ffmpeg(t *testing.T) {
	// Initializing filters, each of which is checked
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]drawbox@a=enable='gt(',setpts@b=nonsense[out:0];[cam:a]volume@c=nonsense[out:1]"))
	got := problems(t, g)
	nodes := make(map[string]bool)
	for _, problem := range got {
		nodes[problem.Node] = true
		assert.NotContains(t, problem.Message, " @ 0x")
	}
	assert.True(t, nodes["a"], got)
	assert.True(t, nodes["b"], got)
	assert.True(t, nodes["c"], got)

	// Configuring, which needs the size of the source
	g = newGraph(t)
	require.NoError(t, g.Parse("[cam:v]crop@big=99999:99999[out:0]"))
	got = problems(t, g)
	require.NotEmpty(t, got)
	assert.Equal(t, "big", got[0].Node)
	assert.Contains(t, got[0].Message, "Invalid too big")
	require.NoError(t, g.Node("big").SetOptions(schema.Opt("w", "32"), schema.Opt("h", "32")))
	validate(t, g)
}

// What FFmpeg logs is in the error for an option
func Test_CheckNode_message(t *testing.T) {
	err := graph.CheckNode(schema.NewFilter("mix", "amix", schema.Opt("inputs", "0")))
	assert.ErrorContains(t, err, "out of range")
	_, _, err = graph.NodePads(schema.NewFilter("small", "scale", schema.Opt("w", "320")))
	assert.ErrorContains(t, err, "Invalid size '320'")
}

// Validating while the graph is edited, and other graphs are validated
func Test_Validate_concurrent(t *testing.T) {
	var wg sync.WaitGroup
	shared := newGraph(t)
	require.NoError(t, shared.Parse("[cam:v]crop@small=32:32[out:0]"))
	for i := range 6 {
		own := newGraph(t)
		require.NoError(t, own.Parse(fmt.Sprintf("[cam:v]crop@n%d=99999:99999[out:0]", i)))
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				v, _ := own.Validate()
				for _, problem := range v.Problems {
					assert.Contains(t, []string{fmt.Sprintf("n%d", i), ""}, problem.Node)
				}
				assert.NoError(t, shared.Node("small").Set("w", fmt.Sprint(16+i)))
				_, err := shared.Validate()
				assert.NoError(t, err)
			}
		}()
	}
	wg.Wait()
}

// An input and an output pad have the same name, so either may be the one
// which isn't linked
func Test_Validate_pad_directions(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]null@a;null@b[out:0]"))
	assert.Equal(t, []schema.Problem{
		{Node: "a", Message: `video output 0 isn't linked: link it to "nullsink" when it isn't used`},
		{Node: "b", Message: "video input 0 isn't linked"},
	}, problems(t, g))
}

// FFmpeg converts the frames before they're copied to each link
func Test_Validate_split_converted(t *testing.T) {
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]format@a=rgb24[out:0];[cam:v]format@b=rgb24[out:1]"))
	got := validate(t, g)
	for _, pad := range []string{"a:0", "b:0"} {
		assert.Equal(t, "yuv420p", got[pad].Format.PixelFormat, pad)
		require.NotNil(t, got[pad].Converted, pad)
		assert.Equal(t, "rgb24", got[pad].Converted.PixelFormat, pad)
	}
}

// A graph has no subtitles, so it can't write a stream of them
func Test_Graph_target_subtitles(t *testing.T) {
	audio, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	require.NoError(t, audio.Set(profile.OptionSampleRate, uint64(44100)))
	require.NoError(t, audio.Set(profile.OptionSampleFormat, "fltp"))
	require.NoError(t, audio.Set(profile.OptionChannelLayout, "stereo"))
	subtitles, err := profile.NewSubtitleProfile("ass")
	require.NoError(t, err)
	w, err := writer.NewWriter(new(bytes.Buffer), profile.OutputWithName("matroska"), writer.WithProfile(0, audio), writer.WithProfile(1, subtitles))
	require.NoError(t, err)
	defer w.Close()
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("file", w)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	assert.Empty(t, g.Nodes())
}

// Only running a graph writes the files which its filters have
func Test_Validate_files(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stats.log")
	require.NoError(t, os.WriteFile(path, []byte("before"), 0o600))
	for name, test := range map[string]struct {
		text   string
		option schema.Option
	}{
		"named":    {"[cam:v]split[a][b];[a][b]psnr@stats[out:0]", schema.Opt("stats_file", path)},
		"alias":    {"[cam:v]split[a][b];[a][b]ssim@stats[out:0]", schema.Opt("f", path)},
		"metadata": {"[cam:v]metadata@stats=print[out:0]", schema.Opt("file", path)},
		"config":   {"[cam:v]curves@stats=vintage[out:0]", schema.Opt("plot", path)},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGraph(t)
			require.NoError(t, g.Parse(test.text))
			require.NoError(t, g.Node("stats").SetOptions(test.option))
			_, err := g.Validate()
			require.NoError(t, err)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, "before", string(data))
		})
	}
}

// The name of a custom layout may be long
func Test_Validate_custom_layout(t *testing.T) {
	const layout = "7 channels (FR+FL+LFE+FC+BR+BL+BC)"
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:a]aformat@a[out:0]"))
	require.NoError(t, g.Node("a").Set("channel_layouts", layout))
	assert.Equal(t, layout, validate(t, g)["out:0"].Format.ChannelLayout)
}

func Test_Validate_files_errors(t *testing.T) {
	dir := t.TempDir()
	for name, path := range map[string]string{
		"missing":   filepath.Join(dir, "missing", "stats.log"),
		"directory": dir,
	} {
		g := newGraph(t)
		require.NoError(t, g.Parse("[cam:v]split[a][b];[a][b]psnr@stats[out:0]"))
		require.NoError(t, g.Node("stats").Set("stats_file", path))
		got := problems(t, g)
		require.Len(t, got, 1, name)
		assert.Equal(t, "stats", got[0].Node, name)
		assert.Contains(t, got[0].Message, `option "stats_file"`, name)
	}

	// A pattern, which is written at the end of the inputs
	g := newGraph(t)
	require.NoError(t, g.Parse("[cam:v]split[a][b];[a][b]signature@s=nb_inputs=2[out:0]"))
	require.NoError(t, g.Node("s").Set("filename", filepath.Join(dir, "sig-%d.bin")))
	validate(t, g)
}

// A graph can be validated from a callback of its reader, which is busy
func Test_Validate_reading(t *testing.T) {
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	g := newGraph(t)
	_, err = g.AddSource("busy", r)
	require.NoError(t, err)

	// More than one link has one problem
	require.NoError(t, g.Parse("[busy:v]null[out:0];[busy:v]null[out:1]"))
	var got []schema.Problem
	require.NoError(t, r.Decode(t.Context(), func(*ff.AVPacket) error {
		got = problems(t, g)
		return io.EOF
	}, nil))
	require.Len(t, got, 1)
	assert.Equal(t, "busy", got[0].Node)
	assert.Contains(t, got[0].Message, "the reader is being read")
	validate(t, g)
}
