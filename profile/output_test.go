package profile_test

import (
	"encoding/json"
	"math"
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func TestOutputForFile(t *testing.T) {
	for name, format := range map[string]string{
		"a.mp4": "mp4", "/b/a.MKV": "matroska", "file:///b/a%20b.wav": "wav", "a.m4a": "ipod",
		"a.ts": "mpegts", "a.m3u8": "hls", "http://host/a.b.mp3": "mp3", "a.webm": "webm",
	} {
		output, err := profile.OutputForFile(name)
		require.NoError(t, err, name)
		assert.Equal(t, format, output.Format, name)
		assert.NotNil(t, output.Context(), name)

		// Its format is one which JSON reads
		data, err := json.Marshal(output)
		require.NoError(t, err)
		var got profile.Output
		require.NoError(t, json.Unmarshal(data, &got))
		assert.Equal(t, output.Context(), got.Context(), name)
	}
	for _, name := range []string{"", "a", "mp4", "a.nothing", "rtmp://host/live"} {
		_, err := profile.OutputForFile(name)
		assert.Error(t, err, name)
	}
}

func TestOutput_Set(t *testing.T) {
	output := profile.OutputWithName("hls")
	require.NotNil(t, output)
	for name, value := range map[string]any{
		"hls_time": 1.5, "hls_list_size": 1000000, "hls_flags": "delete_segments", "strftime": true,
	} {
		require.NoError(t, output.Set(name, value), name)
	}
	assert.JSONEq(t, `{"hls_time":1.5,"hls_list_size":1000000,"hls_flags":"delete_segments","strftime":true}`, string(output.Opts))

	// Replaced, removed, or unchanged by one which isn't valid
	require.NoError(t, output.Set("hls_time", 2))
	require.NoError(t, output.Set("strftime", nil))
	require.NoError(t, output.Set("hls_flags", nil))
	for _, value := range []any{math.NaN(), math.Inf(1), []int{1}, struct{}{}} {
		assert.Error(t, output.Set("hls_time", value))
	}
	assert.Error(t, output.Set("", 1))
	assert.JSONEq(t, `{"hls_time":2,"hls_list_size":1000000}`, string(output.Opts))
	require.NoError(t, output.Set("hls_time", nil))
	require.NoError(t, output.Set("hls_list_size", nil))
	assert.Empty(t, output.Opts)

	// Options which are null in JSON
	require.NoError(t, json.Unmarshal([]byte(`{"format":"hls","options":null}`), output))
	output.Opts = json.RawMessage("null")
	require.NoError(t, output.Set("hls_time", 2))
	assert.JSONEq(t, `{"hls_time":2}`, string(output.Opts))

	// A format which isn't there
	assert.Error(t, profile.OutputWithName("nothing").Set("a", 1))
}

func TestOutput_Supports(t *testing.T) {
	aac, err := profile.NewAudioProfile("aac")
	require.NoError(t, err)
	mpeg4, err := profile.NewVideoProfile("mpeg4")
	require.NoError(t, err)
	assert.True(t, profile.OutputWithName("mp4").Supports(aac))
	assert.True(t, profile.OutputWithName("mp4").Supports(mpeg4))
	assert.False(t, profile.OutputWithName("webm").Supports(aac))
	assert.False(t, profile.OutputWithName("ipod").Supports(nil))

	// FFmpeg doesn't know for these formats
	flac, err := profile.NewAudioProfile("flac")
	require.NoError(t, err)
	assert.False(t, profile.OutputWithName("ogg").Supports(aac))
	assert.True(t, profile.OutputWithName("ogg").Supports(flac))
	for _, name := range []string{"mpegts", "hls"} {
		assert.True(t, profile.OutputWithName(name).Supports(aac), name)
		assert.True(t, profile.OutputWithName(name).Supports(mpeg4), name)
		assert.False(t, profile.OutputWithName(name).Supports(flac), name)
	}
	assert.False(t, profile.OutputWithName("nothing").Supports(aac))
	assert.Equal(t, profile.Audio, aac.Type())
	assert.True(t, profile.OutputWithName("mp3").SupportsArtwork())
	assert.True(t, profile.OutputWithName("matroska").SupportsArtwork())
	assert.False(t, profile.OutputWithName("webm").SupportsArtwork())
	assert.False(t, profile.OutputWithName("asf").SupportsArtwork())
	aiff := profile.OutputWithName("aiff")
	assert.False(t, aiff.SupportsArtwork())
	for _, on := range []any{true, 1, "1", "yes", "y", "on", "enable", "enabled", "True"} {
		require.NoError(t, aiff.Set("write_id3v2", on))
		assert.True(t, aiff.SupportsArtwork(), "%v", on)
	}
	require.NoError(t, aiff.Set("write_id3v2", false))
	assert.False(t, aiff.SupportsArtwork())
	assert.False(t, profile.OutputWithName("nothing").SupportsArtwork())

	// The name's case doesn't matter, and a fragmented MP4 can't
	assert.True(t, profile.OutputWithName("Matroska").SupportsArtwork())
	for option, supports := range map[[2]string]bool{
		{"movflags", "faststart"}: true, {"movflags", "+faststart-empty_moov"}: true, {"frag_duration", "0"}: true,
		{"movflags", "empty_moov"}: false, {"movflags", "faststart+frag_keyframe"}: false, {"movflags", "+cmaf"}: false,
		{"frag_duration", "1000"}: false,
	} {
		mp4 := profile.OutputWithName("mp4")
		require.NoError(t, mp4.Set(option[0], option[1]))
		assert.Equal(t, supports, mp4.SupportsArtwork(), "%v", option)
	}
	assert.Equal(t, profile.Video, mpeg4.Type())
}
