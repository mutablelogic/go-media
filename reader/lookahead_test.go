package reader_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	graph "github.com/mutablelogic/go-media/graph"
	pausetest "github.com/mutablelogic/go-media/internal/pausetest"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// keyframes writes ten seconds of video, with a keyframe each second, which is much
// larger than what FFmpeg keeps of it
func keyframes(t *testing.T) string {
	t.Helper()
	p, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionKeyframeInterval, 25))
	require.NoError(t, p.Set(profile.OptionVideoBitrate, 8000000))
	path := filepath.Join(t.TempDir(), "keyframes.mp4")
	w, err := writer.Create(t.Context(), path, profile.OutputWithName("mp4"))
	require.NoError(t, err)
	g := graph.New()
	defer g.Close()
	_, err = g.AddTarget("out", w, graph.WithProfile(p))
	require.NoError(t, err)
	require.NoError(t, g.Parse("testsrc2=size=320x240:rate=25:duration=10,noise=alls=60:allf=t[out:0]"))
	require.NoError(t, g.Run(t.Context()))
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Greater(t, info.Size(), int64(5<<20))
	return path
}

// first returns when the first packet which is read is
func first(t *testing.T, r *reader.Reader) (at time.Duration, err error) {
	at = -1
	err = r.Decode(t.Context(), func(p *reader.Packet) error {
		at = time.Duration(float64(p.Pts()) * r.Streams()[0].TimeBase().Float(1) * float64(time.Second))
		return io.EOF
	}, nil)
	return at, err
}

// farAway reads near the end, so that a seek asks the server for what's before it, which
// FFmpeg doesn't have. It may read as far as one which is after it, instead of asking.
func farAway(t *testing.T, r *reader.Reader) {
	t.Helper()
	require.NoError(t, r.Seek(t.Context(), 0, 9*time.Second))
	_, err := first(t, r)
	require.NoError(t, err)
}

// Rotation gives up on a network which waits, and goes back to where the reader was
func Test_Rotation_paused(t *testing.T) {
	defer reader.SetAheadTime(time.Second)()
	path := keyframes(t)
	for _, want := range []time.Duration{0, 6 * time.Second} {
		server := pausetest.New(t, path)
		r, err := reader.Open(t.Context(), server.URL, reader.WithInput("", "short_seek_size=1000"))
		require.NoError(t, err)
		defer r.Close()
		farAway(t, r)
		server.Pause()
		require.NoError(t, r.Seek(t.Context(), 0, want))
		start := time.Now()
		assert.Zero(t, r.Rotation(0))
		assert.False(t, r.Mirrored(0))
		assert.Len(t, server.Waiting(), 1)
		assert.Less(t, time.Since(start), 1900*time.Millisecond) // It isn't looked for twice
		at, err := first(t, r)
		require.NoError(t, err)
		assert.Equal(t, want, at)
	}
}

// LookAhead waits until it's cancelled, and the reader then needs a Seek
func Test_LookAhead_paused(t *testing.T) {
	server := pausetest.New(t, keyframes(t))
	r, err := reader.Open(t.Context(), server.URL, reader.WithInput("", "short_seek_size=1000"))
	require.NoError(t, err)
	defer r.Close()
	farAway(t, r)
	server.Pause()
	require.NoError(t, r.Seek(t.Context(), 0, 6*time.Second))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-server.Waiting()
		cancel()
	}()
	assert.Equal(t, context.Canceled, r.LookAhead(ctx, 0))
	_, err = first(t, r)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)

	require.NoError(t, r.Seek(t.Context(), 0, 6*time.Second))
	require.NoError(t, r.LookAhead(t.Context(), 0))
	at, err := first(t, r)
	require.NoError(t, err)
	assert.Equal(t, 6*time.Second, at)

	// There's none to look for
	assert.NoError(t, r.LookAhead(t.Context(), 1))
	require.NoError(t, r.Close())
	assert.Error(t, r.LookAhead(t.Context(), 0))
}
