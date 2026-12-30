package graph_test

import (
	"image"
	"io"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	reader "github.com/mutablelogic/go-media/reader"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// What a filter measures is in its frames' metadata
func Test_Run_metadata(t *testing.T) {
	g := graph.New()
	defer g.Close()
	crop := ""
	_, err := g.AddFrameTarget("out", func(f frame.Frame) error {
		if value, exists := f.(*frame.VideoFrame).Metadata()["lavfi.cropdetect.w"]; exists {
			crop = value
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("color=white:s=320x240:d=1,pad=640:240:160:0,cropdetect=round=2[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	assert.Equal(t, "320", crop)

	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer f.Close()
	assert.Empty(t, f.Metadata())
}

// The rows of a frame are from the top, although vflip only makes them run
// backwards when it's after a source
func Test_Run_vflip(t *testing.T) {
	var images []image.Image
	for _, text := range []string{"[in:v]vflip[out:0]", "[in:v]vflip,copy[out:0]"} {
		g := graph.New()
		r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
		require.NoError(t, err)
		_, err = g.AddSource("in", r)
		require.NoError(t, err)
		_, err = g.AddFrameTarget("out", func(f frame.Frame) error {
			video := f.(*frame.VideoFrame)
			assert.Greater(t, video.Linesize(0), 0)
			assert.NotEmpty(t, video.Bytes(0))
			_, known := video.Time()
			assert.True(t, known)
			img, err := video.Image(frame.WithImageSize(320, 180))
			require.NoError(t, err)
			images = append(images, img)
			return io.EOF
		})
		require.NoError(t, err)
		require.NoError(t, g.Parse(text))
		require.NoError(t, g.Run(t.Context()))
		require.NoError(t, g.Close())
	}
	require.Len(t, images, 2)
	assert.Equal(t, images[1], images[0])
}
