package reader_test

import (
	"bytes"
	"os"
	"slices"
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func TestReader_FirstStream(t *testing.T) {
	r, err := reader.Open(t.Context(), "../etc/test/sample_with_artwork.mp4")
	require.NoError(t, err)
	defer r.Close()
	index, exists := r.FirstStream(profile.Video)
	assert.True(t, exists)
	assert.Equal(t, 0, index)
	index, exists = r.FirstStream(profile.Audio)
	assert.True(t, exists)
	assert.Equal(t, 1, index)
	_, exists = r.FirstStream(profile.Subtitle)
	assert.False(t, exists)
}

func TestReader_BestStream(t *testing.T) {
	for _, test := range []struct {
		file    string
		media   profile.CodecType
		related []int
		index   int
		exists  bool
	}{
		// The default streams, although others are before them
		{"streams.mkv", profile.Video, nil, 3, true},
		{"streams.mkv", profile.Audio, nil, 2, true},
		{"streams.mkv", profile.Subtitle, nil, 0, false},

		// The largest picture, as the bitrates aren't known
		{"programs.ts", profile.Video, nil, 2, true},

		// The audio of a video's program, or any when it has none
		{"programs.ts", profile.Audio, nil, 1, true},
		{"programs.ts", profile.Audio, []int{0}, 1, true},
		{"programs.ts", profile.Audio, []int{2}, 4, true},
		{"programs.ts", profile.Audio, []int{5}, 1, true},

		// Artwork isn't a stream
		{"sample_with_artwork.mp3", profile.Video, nil, 0, false},
		{"sample_with_artwork.mp4", profile.Video, nil, 0, true},
	} {
		r, err := reader.Open(t.Context(), "../etc/test/" + test.file)
		require.NoError(t, err)
		index, exists := r.BestStream(test.media, test.related...)
		assert.Equal(t, test.exists, exists, "%+v", test)
		assert.Equal(t, test.index, index, "%+v", test)

		// Closed
		require.NoError(t, r.Close())
		_, exists = r.BestStream(test.media)
		assert.False(t, exists)
	}
}

func TestReader_BestStreamOf(t *testing.T) {
	r, err := reader.Open(t.Context(), "../etc/test/programs.ts")
	require.NoError(t, err)
	defer r.Close()
	for _, test := range []struct {
		streams, related []int
		index            int
		exists           bool
	}{
		// The program's own, although another has a higher bitrate
		{[]int{1, 2, 3}, []int{2}, 3, true},
		{[]int{1, 2, 3, 4}, []int{2}, 4, true},
		{[]int{1, 2}, []int{2}, 1, true},
		{[]int{3, 4}, nil, 4, true},

		// None of the type, and not a stream
		{[]int{0, 2}, nil, 0, false},
		{[]int{99}, nil, 0, false},
		{nil, nil, 0, false},
	} {
		index, exists := r.BestStreamOf(profile.Audio, test.streams, test.related...)
		assert.Equal(t, test.exists, exists, "%+v", test)
		assert.Equal(t, test.index, index, "%+v", test)
	}
}

// A program's audio which is listed, but has no packets, isn't replaced with another
// program's
func TestReader_BestStream_empty(t *testing.T) {
	data, err := os.ReadFile("../etc/test/programs.ts")
	require.NoError(t, err)
	const size, pid = 188, 0x101 // Stream 1
	var without []byte
	for packet := range slices.Chunk(data, size) {
		if int(packet[1]&0x1f)<<8|int(packet[2]) != pid {
			without = append(without, packet...)
		}
	}
	require.Less(t, len(without), len(data))
	r, err := reader.NewReader(bytes.NewReader(without))
	require.NoError(t, err)
	defer r.Close()

	// Streams are in the order they're found
	video, audio := -1, -1
	for index, stream := range r.Streams() {
		switch {
		case stream.Type() == profile.Audio && stream.Par().SampleRate() == 0:
			audio = index
		case stream.Type() == profile.Video && (video < 0 || index < video):
			video = index
		}
	}
	require.GreaterOrEqual(t, audio, 0)
	index, exists := r.BestStream(profile.Audio, video)
	assert.True(t, exists)
	assert.Equal(t, audio, index)

	// It isn't the best of them all
	index, exists = r.BestStream(profile.Audio)
	assert.True(t, exists)
	assert.NotEqual(t, audio, index)
}
