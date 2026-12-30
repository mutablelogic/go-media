package graph_test

import (
	"testing"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	schema "github.com/mutablelogic/go-media/graph/schema"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A source's "v" and "a" are its best streams, of those chosen
func Test_Graph_best(t *testing.T) {
	for _, test := range []struct {
		file         string
		opts         []graph.SourceOpt
		video, audio string
	}{
		{"streams.mkv", nil, "3", "2"},
		{"streams.mkv", []graph.SourceOpt{graph.WithStreams(0, 1)}, "0", "1"},
		{"streams.mkv", []graph.SourceOpt{graph.WithStreams(1, 2)}, "", "2"},
		{"programs.ts", nil, "2", "4"},
		{"programs.ts", []graph.SourceOpt{graph.WithStreams(1, 2, 3)}, "2", "3"},
		{"programs.ts", []graph.SourceOpt{graph.WithStreams(0, 1, 3)}, "0", "1"},
	} {
		g := newGraph(t)
		source, err := g.AddSource("in", open(t, test.file), test.opts...)
		require.NoError(t, err)
		_, pads := source.Pads()
		named := make(map[string]string)
		for _, pad := range pads {
			if pad.Name != "" {
				named[pad.Name] = pad.Pad.Pad
			}
		}
		assert.Equal(t, test.video, named[schema.PadVideo], "%+v", test)
		assert.Equal(t, test.audio, named[schema.PadAudio], "%+v", test)
	}
}
