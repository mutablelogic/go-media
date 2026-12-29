package graph_test

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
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
