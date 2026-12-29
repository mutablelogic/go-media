package graph

import (
	"io"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// None of a filter's frames wait in it, when one of its outputs isn't needed
// any more, or as much as the other
func Test_generator_queue(t *testing.T) {
	movie, err := filepath.Abs(filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	movie = "movie@film='" + strings.ReplaceAll(filepath.ToSlash(movie), ":", `\:`) + "':streams=dv+da"
	for _, text := range []string{
		movie + "[v][out:0];[v]trim=end_frame=1[out:1]",
		movie + "[v][out:0];[v]nullsink",
	} {
		g := New()
		defer g.Close()
		frames, waiting := 0, 0
		_, err := g.AddFrameTarget("out", func(frame.Frame) error {
			frames++
			g.mu.Lock()
			r := g.run
			g.mu.Unlock()
			for _, sink := range r.build.generators["film"].sinks {
				assert.Nil(t, ff.AVBufferSink_get_hw_frames_ctx(sink))
				if f, err := r.build.frame(sink, 0, ff.AV_BUFFERSINK_FLAG_NO_REQUEST); err == nil {
					waiting++
					f.Close()
				} else if err != io.EOF {
					assert.ErrorIs(t, err, syscall.EAGAIN)
				}
			}
			return nil
		})
		require.NoError(t, err)
		require.NoError(t, g.Parse(text))
		require.NoError(t, g.Run(t.Context()))
		assert.Greater(t, frames, 100, text)
		assert.Zero(t, waiting, text)
	}
}
