package graph

import (
	"context"
	"sync"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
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

// maxPlanes is the most planes a frame's size is counted from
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

// push adds a frame, which the queue then owns, without waiting, and closes
// those which were read more than maxDelay before it, and the oldest when
// there's more than maxLiveSize
func (q *liveQueue) push(f frame.Frame, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	size := frameSize(f)
	for len(q.frames) > 0 && (at.Sub(q.frames[0].at) > maxDelay || q.size+size > maxLiveSize) {
		q.shift().Close()
	}
	q.frames = append(q.frames, liveFrame{f, at, size})
	q.size += size
	q.signal()
}

// shift removes the oldest frame, and returns it
func (q *liveQueue) shift() frame.Frame {
	f := q.frames[0]
	q.frames[0].Frame = nil
	q.frames = q.frames[1:]
	q.size -= f.size
	return f.Frame
}

// peek waits for a frame, and calls a function with it, without taking it. It
// returns false when the queue has ended, or it's cancelled.
func (q *liveQueue) peek(ctx context.Context, fn func(frame.Frame)) bool {
	return q.wait(ctx, func() { fn(q.frames[0].Frame) })
}

// pop waits for a frame, and returns false when the queue has ended, or it's
// cancelled
func (q *liveQueue) pop(ctx context.Context) (f frame.Frame, ok bool) {
	ok = q.wait(ctx, func() { f = q.shift() })
	return f, ok
}

// wait calls a function, with the queue locked, when there's a frame
func (q *liveQueue) wait(ctx context.Context, fn func()) bool {
	for {
		q.mu.Lock()
		ready, closed := len(q.frames) > 0, q.closed
		if ready {
			fn()
		}
		q.mu.Unlock()
		if ready || closed {
			return ready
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
	size := 0
	if raw := avframe(f); raw != nil {
		for plane := range maxPlanes {
			size += raw.Planesize(plane)
		}
	}
	return size
}
