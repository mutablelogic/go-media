package writer_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	// Packages
	gomedia "github.com/mutablelogic/go-media"
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// write writes four seconds of silence, and returns the error from creating it
func write(t *testing.T, path string, output *profile.Output, opts ...writer.Opt) error {
	t.Helper()
	p, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	require.NoError(t, p.Set(profile.OptionSampleRate, 16000))
	require.NoError(t, p.Set(profile.OptionSampleFormat, "fltp"))
	require.NoError(t, p.Set(profile.OptionChannelLayout, "mono"))
	w, err := writer.Create(t.Context(), path, output, append(opts, writer.WithProfile(0, p))...)
	if err != nil {
		return err
	}
	f, err := frame.NewAudioFrame(0)
	require.NoError(t, err)
	defer f.Close()
	for range 40 {
		require.NoError(t, f.FromFloat32(make([]float32, 1600), 16000, 1))
		require.NoError(t, w.Encode(f))
	}
	return w.Close()
}

// The format's options are used: HLS has a segment for each second
func TestCreate_OutputOptions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "live.m3u8")
	output, err := profile.OutputForFile(path)
	require.NoError(t, err)
	require.NoError(t, output.Set("hls_time", 1))
	require.NoError(t, output.Set("hls_list_size", 1000000))
	require.NoError(t, write(t, path, output))
	segments, err := filepath.Glob(filepath.Join(dir, "*.ts"))
	require.NoError(t, err)
	assert.InDelta(t, 4, len(segments), 1)

	// One which the format doesn't have
	output = profile.OutputWithName("mp4")
	require.NoError(t, output.Set("hls_time", 1))
	err = write(t, filepath.Join(dir, "a.mp4"), output)
	assert.ErrorIs(t, err, gomedia.ErrBadParameter)
	assert.ErrorContains(t, err, "hls_time")

	// Something after the options
	for _, opts := range []string{`{"movflags":"faststart"} junk`, `{"movflags":"faststart"}{}`} {
		output = profile.OutputWithName("mp4")
		output.Opts = json.RawMessage(opts)
		assert.ErrorIs(t, write(t, filepath.Join(dir, "a.mp4"), output), gomedia.ErrBadParameter)
	}
}

// The last tag with a key is the one which is written
func TestWithMetadata_Replace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.mp4")
	require.NoError(t, write(t, path, profile.OutputWithName("mp4"), writer.WithMetadata(
		gomedia.NewMetadata("title", "First"), gomedia.NewMetadata("artist", "Someone"), gomedia.NewMetadata("title", "Second"),
	)))
	r, err := reader.Open(t.Context(), path)
	require.NoError(t, err)
	defer r.Close()
	title, artist := r.Metadata("title"), r.Metadata("artist")
	require.Len(t, title, 1)
	require.Len(t, artist, 1)
	assert.Equal(t, "Second", title[0].Value())
	assert.Equal(t, "Someone", artist[0].Value())
}
