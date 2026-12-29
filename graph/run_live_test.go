package graph

import (
	"context"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

func Test_liveQueue(t *testing.T) {
	q, start := newLiveQueue(), time.Now()
	push := func(stream int, after time.Duration) *frame.VideoFrame {
		f, err := frame.NewVideoFrame(stream)
		require.NoError(t, err)
		q.push(f, start.Add(after))
		return f
	}
	first := push(0, 0)
	push(1, maxDelay/2)
	push(2, maxDelay)
	assert.NotNil(t, first.AVFrame)
	push(3, maxDelay+1)
	assert.Nil(t, first.AVFrame, "the first is closed")

	// What's left is taken in order, after the end too
	q.close()
	for i := 1; i <= 3; i++ {
		f, ok := q.pop(t.Context())
		require.True(t, ok)
		assert.Equal(t, i, f.Stream())
		assert.NoError(t, f.Close())
	}
	_, ok := q.pop(t.Context())
	assert.False(t, ok)

	// Waiting ends with the queue
	q = newLiveQueue()
	done := make(chan bool)
	go func() { _, ok := q.pop(t.Context()); done <- ok }()
	q.close()
	assert.False(t, <-done)

	// Or when it's cancelled
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, ok = newLiveQueue().pop(ctx)
	assert.False(t, ok)
}

// Frames which are read at once, faster than they play
func Test_liveQueue_size(t *testing.T) {
	q, now := newLiveQueue(), time.Now()
	for i := range 4 {
		f, err := frame.NewVideoFrame(i)
		require.NoError(t, err)
		q.push(f, now)
		if i < 3 {
			q.frames[len(q.frames)-1].size, q.size = maxLiveSize/2, q.size+maxLiveSize/2
		}
	}
	assert.Equal(t, maxLiveSize, q.size)
	f, ok := q.pop(t.Context())
	require.True(t, ok)
	assert.Equal(t, 1, f.Stream())
	assert.Equal(t, maxLiveSize/2, q.size)
	assert.NoError(t, f.Close())
}

// Frames are late when nothing has been read since, but the newest is kept
func Test_liveQueue_stalled(t *testing.T) {
	q, at := newLiveQueue(), time.Now().Add(-10*maxDelay)
	for i := range 3 {
		f, err := frame.NewVideoFrame(i)
		require.NoError(t, err)
		f.AVFrame.SetBestEffortTs(int64(10 + i))
		f.AVFrame.SetTimeBase(ff.AVUtil_rational(1, 1))
		q.push(f, at)
	}
	f, ok := q.pop(t.Context())
	require.True(t, ok)
	assert.Equal(t, 2, f.Stream())
	assert.NoError(t, f.Close())

	// When it starts is still when the first was
	begin, ok := q.start(t.Context())
	require.True(t, ok)
	assert.Equal(t, 10*time.Second, begin)
}

func Test_liveQueue_untimed(t *testing.T) {
	q := newLiveQueue()
	f, err := frame.NewVideoFrame(0)
	require.NoError(t, err)
	defer f.Close()
	f.AVFrame.SetBestEffortTs(int64(ff.AV_NOPTS_VALUE))
	q.push(f, time.Now())

	// It isn't waited for
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, ok := q.start(ctx)
	assert.False(t, ok)
	assert.NoError(t, ctx.Err())
}

// Each channel is counted once, though there are more than a frame's planes
func Test_frameSize(t *testing.T) {
	for _, channels := range []int{1, 2, 12} {
		for _, format := range []ff.AVSampleFormat{ff.AV_SAMPLE_FMT_FLTP, ff.AV_SAMPLE_FMT_FLT} {
			f, err := frame.NewAudioFrame(0)
			require.NoError(t, err)
			var layout ff.AVChannelLayout
			ff.AVUtil_channel_layout_default(&layout, channels)
			require.NoError(t, f.AVFrame.SetChannelLayout(layout))
			f.AVFrame.SetSampleFormat(format)
			f.AVFrame.SetNumSamples(1024)
			assert.Equal(t, 1024*4*channels, frameSize(f))
			assert.NoError(t, f.Close())
		}
	}
}

// Frames without timestamps, then those which have one, which follow them, from
// either of a source's streams
func Test_sourcePad_untimed(t *testing.T) {
	ms, c := ff.AVUtil_rational(1, 1000), new(clock)
	audio, video := &sourcePad{timebase: ms, clock: c}, &sourcePad{timebase: ms, clock: c}
	audio.ended(60)
	assert.Equal(t, int64(60), video.from(10040, ms))
	assert.Equal(t, int64(80), audio.from(10060, ms))
}

func Test_clock(t *testing.T) {
	ms, us := ff.AVUtil_rational(1, 1000), ff.AVUtil_rational(1, 1000000)
	c := new(clock)
	for _, start := range []time.Duration{10 * time.Second, 9 * time.Second, 12 * time.Second} {
		c.earliest(start)
	}
	assert.Equal(t, int64(3000000), c.from(12000, ms, us))
	assert.Equal(t, int64(3500000), c.from(12500, ms, us))
}
