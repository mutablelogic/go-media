package reader_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// stream returns the sample as MPEG-TS, whose timestamps start at a time
func stream(t *testing.T, start time.Duration) []byte {
	t.Helper()
	r, err := reader.Open(t.Context(), "../etc/test/sample.mp4")
	require.NoError(t, err)
	defer r.Close()
	output := profile.OutputWithName("mpegts")
	require.NoError(t, output.Set("output_ts_offset", start.Seconds()))
	var opts []writer.Opt
	for index, p := range r.Streams() {
		opts = append(opts, writer.WithProfile(index, p))
	}
	path := filepath.Join(t.TempDir(), "a.ts")
	w, err := writer.Create(t.Context(), path, output, opts...)
	require.NoError(t, err)
	require.NoError(t, r.Decode(t.Context(), w.WritePacket, nil))
	require.NoError(t, w.Close())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

// jumps returns how many times a stream's packets go backwards, the longest time
// between two, and the time from the first to the last
func jumps(t *testing.T, data []byte, opts ...reader.Opt) (backwards int, longest, total time.Duration) {
	t.Helper()
	r, err := reader.NewReader(bytes.NewReader(data), opts...)
	require.NoError(t, err)
	defer r.Close()
	first, last := make(map[int]time.Duration), make(map[int]time.Duration)
	require.NoError(t, r.Decode(t.Context(), func(p *reader.Packet) error {
		at, known := r.PacketTime(p)
		if !known {
			return nil
		}
		stream := p.StreamIndex()
		if before, exists := last[stream]; !exists {
			first[stream] = at
		} else if at < before {
			backwards++
		} else {
			longest = max(longest, at-before)
		}
		last[stream] = at
		total = max(total, at-first[stream])
		return nil
	}, nil))
	return backwards, longest, total
}

// A sender which restarts has timestamps from its start, which for MPEG-TS are
// earlier, or much later when the difference is taken as its clock wrapping
func Test_WithContinuous(t *testing.T) {
	restarted := stream(t, 0)
	for name, start := range map[string]time.Duration{"start": 0, "backwards": 5 * time.Second, "forwards": time.Hour} {
		t.Run(name, func(t *testing.T) {
			data := append(stream(t, start), restarted...)
			backwards, longest, _ := jumps(t, data)
			assert.True(t, backwards > 0 || longest > time.Hour, "%d, %v", backwards, longest)

			backwards, longest, total := jumps(t, data, reader.WithContinuous())
			assert.Zero(t, backwards)
			assert.Less(t, longest, time.Second)
			assert.InDelta(t, 10.6, total.Seconds(), 0.5)
		})
	}

	// Without a jump, nothing changes
	_, longest, total := jumps(t, restarted)
	_, longest2, total2 := jumps(t, restarted, reader.WithContinuous())
	assert.Equal(t, longest, longest2)
	assert.Equal(t, total, total2)
}

// Frames are decoded with the timestamps too
func Test_WithContinuous_decode(t *testing.T) {
	data := append(stream(t, 5*time.Second), stream(t, 0)...)
	r, err := reader.NewReader(bytes.NewReader(data), reader.WithContinuous())
	require.NoError(t, err)
	defer r.Close()
	index, exists := r.FirstStream(profile.Audio)
	require.True(t, exists)
	n, last := 0, time.Duration(0)
	decoder, err := reader.NewDecoder(func(f frame.Frame) error {
		at, _ := f.(*frame.AudioFrame).Time()
		if n++; n > 1 {
			assert.Greater(t, at, last)
		}
		last = at
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, decoder.Add(index))
	require.NoError(t, r.Decode(t.Context(), nil, decoder))
	assert.Greater(t, n, 200)
}
