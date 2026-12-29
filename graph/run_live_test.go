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

func Test_clock(t *testing.T) {
	ms, us := ff.AVUtil_rational(1, 1000), ff.AVUtil_rational(1, 1000000)
	c := new(clock)
	for _, start := range []time.Duration{10 * time.Second, 9 * time.Second, 12 * time.Second} {
		c.earliest(start)
	}
	assert.Equal(t, int64(3000000), c.from(12000, ms, us))
	assert.Equal(t, int64(3500000), c.from(12500, ms, us))
}
