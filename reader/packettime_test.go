package reader_test

import (
	"testing"
	"time"

	// Packages
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func TestReader_PacketTime(t *testing.T) {
	r, err := reader.Open(t.Context(), "../etc/test/sample.mp3")
	require.NoError(t, err)
	defer r.Close()
	stream, exists := r.FirstStream(profile.Audio)
	require.True(t, exists)

	// Each packet is after the one before it, up to the file's duration
	var last time.Duration
	n := 0
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		if p.StreamIndex() != stream {
			return nil
		}
		at, known := r.PacketTime(p)
		assert.True(t, known)
		if n++; n > 1 {
			assert.Greater(t, at, last)
		}
		last = at
		return nil
	}, nil))
	assert.InDelta(t, r.Duration().Seconds(), last.Seconds(), 0.1)

	_, known := r.PacketTime(nil)
	assert.False(t, known)
}
