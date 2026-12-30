package reader_test

import (
	"testing"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func TestReader_FirstStream(t *testing.T) {
	r, err := reader.Open("../etc/test/sample_with_artwork.mp4")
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

		// The audio of a video's program, or any when it has none
		{"programs.ts", profile.Audio, nil, 1, true},
		{"programs.ts", profile.Audio, []int{0}, 1, true},
		{"programs.ts", profile.Audio, []int{2}, 3, true},
		{"programs.ts", profile.Audio, []int{4}, 1, true},

		// Artwork isn't a stream
		{"sample_with_artwork.mp3", profile.Video, nil, 0, false},
		{"sample_with_artwork.mp4", profile.Video, nil, 0, true},
	} {
		r, err := reader.Open("../etc/test/" + test.file)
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
