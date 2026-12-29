package graph

import (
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
	ready  *sync.Cond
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
	q := new(liveQueue)
	q.ready = sync.NewCond(&q.mu)
	return q
}

// close ends the queue, once the frames in it are taken
func (q *liveQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.ready.Signal()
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
	q.ready.Signal()
}

// pop waits for a frame, and returns false when the queue has ended
func (q *liveQueue) pop() (frame.Frame, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.frames) == 0 && !q.closed {
		q.ready.Wait()
	}
	if len(q.frames) == 0 {
		return nil, false
	}
	f := q.frames[0].Frame
	q.frames[0].Frame = nil
	q.frames = q.frames[1:]
	return f, true
}
