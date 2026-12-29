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
	closed bool
}

type liveFrame struct {
	frame.Frame
	at time.Time // When it was read
}

////////////////////////////////////////////////////////////////////////////////
// GLOBALS

// maxDelay is how far behind a live source the graph can be before frames are
// left out
const maxDelay = time.Second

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
// those which were read more than maxDelay before it
func (q *liveQueue) push(f frame.Frame, at time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	late := 0
	for late < len(q.frames) && at.Sub(q.frames[late].at) > maxDelay {
		q.frames[late].Close()
		q.frames[late].Frame = nil
		late++
	}
	q.frames = append(q.frames[late:], liveFrame{f, at})
	q.signal()
}

// pop waits for a frame, and returns false when the queue has ended, or it's
// cancelled
func (q *liveQueue) pop(ctx context.Context) (frame.Frame, bool) {
	for {
		if f, closed := q.next(); f != nil || closed {
			return f, f != nil
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-q.ready:
		}
	}
}

// next returns the oldest frame, or nil, and whether there are no more
func (q *liveQueue) next() (frame.Frame, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.frames) == 0 {
		return nil, q.closed
	}
	f := q.frames[0].Frame
	q.frames[0].Frame = nil
	q.frames = q.frames[1:]
	return f, false
}

func (q *liveQueue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}
