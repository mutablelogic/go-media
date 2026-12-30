package graph_test

import (
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// Video which is stored sideways, as a phone's is, is turned upright
func Test_Run_rotation(t *testing.T) {
	open := func(opts ...graph.SourceOpt) *graph.Graph {
		t.Helper()
		r, err := reader.Open(t.Context(), samplePath("rotated.mp4"))
		require.NoError(t, err)
		g := graph.New()
		t.Cleanup(func() { g.Close() })
		_, err = g.AddSource("cam", r, opts...)
		require.NoError(t, err)
		return g
	}
	run := func(text string, opts ...graph.SourceOpt) (result []string) {
		t.Helper()
		g := open(opts...)
		_, err := g.AddFrameTarget("out", pictures(&result))
		require.NoError(t, err)
		require.NoError(t, g.Parse(text))
		require.NoError(t, g.Run(t.Context()))
		require.NotEmpty(t, result)
		return result
	}

	// It's as when it's turned by a filter, for each of its links
	stored := run("[cam:v]format=rgba[out:0]", graph.WithoutRotation())
	want := run("[cam:v]transpose=cclock,format=rgba[out:0]", graph.WithoutRotation())
	assert.Contains(t, stored[0], " 320x240 ")
	assert.Contains(t, want[0], " 240x320 ")
	assert.Equal(t, want, run("[cam:v]format=rgba[out:0]"))
	assert.Equal(t, want, run("[cam:v]format=rgba[out:0];[cam:v]nullsink"))

	// Validating gives the size it's displayed at, and the file has it
	g := open()
	path := addPath(t, g, "mp4")
	require.NoError(t, g.Parse("[cam:0][file:0]"))
	v, err := g.Validate()
	require.NoError(t, err)
	require.Len(t, v.Links, 1)
	assert.Equal(t, []int{240, 320}, []int{v.Links[0].Format.Width, v.Links[0].Format.Height})
	require.NoError(t, g.Run(t.Context()))
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	par := r.Streams()[0].Par()
	assert.Equal(t, []int{240, 320}, []int{par.Width(), par.Height()})
	assert.Zero(t, r.Rotation(0))
}

// Frames keep their display matrix only when they aren't turned
func Test_Run_rotation_matrix(t *testing.T) {
	for _, test := range []struct {
		opts []graph.SourceOpt
		want bool
	}{{nil, false}, {[]graph.SourceOpt{graph.WithoutRotation()}, true}} {
		r, err := reader.Open(t.Context(), samplePath("rotated.mp4"))
		require.NoError(t, err)
		g := graph.New()
		_, err = g.AddSource("cam", r, test.opts...)
		require.NoError(t, err)
		frames := 0
		_, err = g.AddFrameTarget("out", func(f frame.Frame) error {
			frames++
			assert.Equal(t, test.want, ff.AVUtil_frame_has_side_data(f.(*frame.VideoFrame).AVFrame, ff.AV_FRAME_DATA_DISPLAYMATRIX))
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, g.Link(pad(t, "cam:0"), pad(t, "out:0")))
		require.NoError(t, g.Run(t.Context()))
		assert.NotZero(t, frames)
		require.NoError(t, g.Close())
	}
}
