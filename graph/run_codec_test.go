package graph_test

import (
	"path/filepath"
	"testing"

	// Packages
	graph "github.com/mutablelogic/go-media/graph"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// A codec's level, and the color space of its video, aren't set unless they
// were asked for
func Test_Run_Codecs(t *testing.T) {
	for _, test := range []struct{ format, codec string }{
		{"mpegts", ""}, // MPEG-2
		{"mpeg", ""},   // MPEG-1
		{"matroska", "mpeg4"},
		{"matroska", "libx264"},
		{"matroska", "libvpx-vp9"},
	} {
		t.Run(test.format+" "+test.codec, func(t *testing.T) {
			var opts []graph.TargetOpt
			if test.codec != "" {
				if ff.AVCodec_find_encoder_by_name(test.codec) == nil {
					t.Skip("the encoder isn't in this build")
				}
				opts = append(opts, graph.WithProfile(videoProfile(t, test.codec, nil)))
			}
			path := filepath.Join(t.TempDir(), "out")
			w, err := writer.Create(t.Context(), path, profile.OutputWithName(test.format))
			require.NoError(t, err)
			g := graph.New()
			defer g.Close()
			_, err = g.AddTarget("file", w, opts...)
			require.NoError(t, err)
			require.NoError(t, g.Parse("testsrc2=size=64x48:rate=25:duration=0.4[file:0]"))
			require.NoError(t, g.Run(t.Context()))

			r, err := reader.Open(t.Context(), path)
			require.NoError(t, err)
			defer r.Close()
			stream := r.Streams()[0]
			require.NotNil(t, stream)
			assert.Equal(t, 64, stream.Par().Width())
			assert.NotEqual(t, ff.AVCOL_SPC_RGB, stream.Par().ColorSpace())
			assert.Len(t, decode(t, path)[0].at, 10)
		})
	}
}
