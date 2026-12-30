package graph_test

import (
	"path/filepath"
	"testing"
	"time"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A target ends with the first of its streams, whichever it is, and when the
// others have no end
func Test_WithShortest(t *testing.T) {
	video, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	for name, test := range map[string]struct {
		graph    string
		opts     []graph.TargetOpt
		duration time.Duration
	}{
		"longest": {"testsrc2=s=160x120:d=1[out:0];sine=d=4[out:1]", nil, 4 * time.Second},
		"video":   {"testsrc2=s=160x120:d=1[out:0];sine[out:1]", []graph.TargetOpt{graph.WithShortest()}, time.Second},
		"audio":   {"testsrc2=s=160x120[out:0];sine=d=1[out:1]", []graph.TargetOpt{graph.WithShortest()}, time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "a.mp4")
			g := graph.New()
			defer g.Close()
			w, err := writer.Create(t.Context(), path, profile.OutputWithName("mp4"))
			require.NoError(t, err)
			_, err = g.AddTarget("out", w, append(test.opts, graph.WithProfile(video))...)
			require.NoError(t, err)
			require.NoError(t, g.Parse(test.graph))
			require.NoError(t, g.Run(t.Context()))

			r, err := reader.Open(t.Context(), path)
			require.NoError(t, err)
			defer r.Close()
			assert.Len(t, r.Streams(), 2)
			assert.InDelta(t, test.duration.Seconds(), r.Duration().Seconds(), 0.3)
		})
	}
}
