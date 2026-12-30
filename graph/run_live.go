package graph

import (
	"context"
	"sync"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// liveQueue is the frames of a source which can't wait: the oldest are left out
// when the graph is behind
type liveQueue struct {
	mu     sync.Mutex
	ready  chan struct{} // Has a value when there's a frame, or it's closed
	frames []liveFrame
	size   int // Of the frames, in bytes

	begun  bool          // A frame has been read, though it may have been left out
	begin  time.Duration // The timestamp of the first
	timed  bool          // The first has a timestamp
	closed bool
}

type liveFrame struct {
	frame.Frame
	at   time.Time // When it was read
	size int
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxDelay is how far behind a live source the graph can be before frames are
// left out
const maxDelay = time.Second

// maxLiveSize is how many bytes of a live source's frames wait for the graph,
// as they may be read much faster than they play, such as when a network
// stream catches up
const maxLiveSize = 512 << 20

// maxPlanes is the most planes a video frame's size is counted from
const maxPlanes = 8

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

func newLiveQueue() *liveQueue {
	return &liveQueue{ready: make(chan struct{}, 1)}
}

// close ends the queue, once the frames in it are taken
func (q *liveQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.signal()
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

// push adds a frame, which the queue then owns, without waiting, and leaves
// out those which are late, and the oldest when there's more than maxLiveSize
func (q *liveQueue) push(f frame.Frame, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.begun {
		q.begun = true
		q.begin, q.timed = frameTime(f)
	}
	size := frameSize(f)
	q.frames = append(q.frames, liveFrame{f, at, size})
	q.size += size
	q.expire(at)
	q.signal()
}

// expire closes the frames which were read more than maxDelay before a time,
// and the oldest when there's more than maxLiveSize, but never the newest, as
// the next may be a long time after it
func (q *liveQueue) expire(now time.Time) {
	for len(q.frames) > 1 && (now.Sub(q.frames[0].at) > maxDelay || q.size > maxLiveSize) {
		q.shift().Close()
	}
}

// shift removes the oldest frame, and returns it
func (q *liveQueue) shift() frame.Frame {
	f := q.frames[0]
	q.frames[0].Frame = nil
	q.frames = q.frames[1:]
	q.size -= f.size
	return f.Frame
}

// start waits for the first frame to be read, and returns its timestamp, or
// false when it has none, the queue has ended without one, or it's cancelled
func (q *liveQueue) start(ctx context.Context) (begin time.Duration, ok bool) {
	q.wait(ctx, func() bool {
		begin, ok = q.begin, q.timed
		return q.begun
	})
	return begin, ok
}

// pop waits for a frame, and returns false when the queue has ended, or it's
// cancelled. Every frame which is left at the end is returned.
func (q *liveQueue) pop(ctx context.Context) (f frame.Frame, ok bool) {
	ok = q.wait(ctx, func() bool {
		if !q.closed {
			q.expire(time.Now())
		}
		if len(q.frames) == 0 {
			return false
		}
		f = q.shift()
		return true
	})
	return f, ok
}

// wait calls a function, with the queue locked, until it returns true, or the
// queue has ended, or it's cancelled
func (q *liveQueue) wait(ctx context.Context, fn func() bool) bool {
	for {
		q.mu.Lock()
		ok, closed := fn(), q.closed
		q.mu.Unlock()
		if ok || closed {
			return ok
		}
		select {
		case <-ctx.Done():
			return false
		case <-q.ready:
		}
	}
}

func (q *liveQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE FUNCTIONS

// frameSize returns the size of a frame's data, in bytes
func frameSize(f frame.Frame) int {
	raw := avframe(f)
	if raw == nil {
		return 0
	} else if samples := raw.NumSamples(); samples > 0 {
		return samples * raw.NumChannels() * ff.AVUtil_get_bytes_per_sample(raw.SampleFormat())
	}
	size := 0
	for plane := range maxPlanes {
		// Negative when the picture is stored from the bottom up
		n := raw.Planesize(plane)
		size += max(n, -n)
	}
	return size
}

// frameTime returns a frame's timestamp, and false when it has none
func frameTime(f frame.Frame) (time.Duration, bool) {
	raw := avframe(f)
	if raw == nil || raw.BestEffortTs() == int64(ff.AV_NOPTS_VALUE) {
		return 0, false
	}
	return time.Duration(ff.AVUtil_rational_rescale_q(raw.BestEffortTs(), raw.TimeBase(), nanoseconds)), true
}
