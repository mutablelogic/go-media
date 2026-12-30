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
