// Package interrupt stops what FFmpeg is waiting for, such as a network, when a
// context is cancelled.
package interrupt

import (
	"context"
	"sync"
	"time"

	// Packages
	ff "github.com/mutablelogic/go-media/sys/ffmpeg80"
)

////////////////////////////////////////////////////////////////////////////////
// TYPES

// Interrupt is one reader's or writer's, for as long as it's open
type Interrupt struct {
	mu  sync.Mutex
	ctx *ff.AVInterrupt // Or nil when it's closed
}

////////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// New returns an interrupt, or nil when it can't be allocated
func New() *Interrupt {
	ctx := ff.AVFormat_interrupt_alloc()
	if ctx == nil {
		return nil
	}
	return &Interrupt{ctx: ctx}
}

// Close frees the interrupt, once what uses it is closed
func (i *Interrupt) Close() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.ctx != nil {
		ff.AVFormat_interrupt_free(i.ctx)
		i.ctx = nil
	}
}

////////////////////////////////////////////////////////////////////////////////
// PUBLIC METHODS

// Context returns FFmpeg's interrupt
func (i *Interrupt) Context() *ff.AVInterrupt {
	return i.ctx
}

// IsSet returns whether FFmpeg is being stopped
func (i *Interrupt) IsSet() bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.ctx != nil && i.ctx.IsSet()
}

// Watch stops FFmpeg once a context has been cancelled for a time, until the
// function it returns is called, which can be more than once
func (i *Interrupt) Watch(ctx context.Context, delay time.Duration) (stop func()) {
	if ctx.Done() == nil {
		return func() {}
	}
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		if delay > 0 {
			select {
			case <-done:
				return
			case <-time.After(delay):
			}
		}
		i.set(true)
	}()
	return sync.OnceFunc(func() {
		close(done)
		<-ended
		i.set(false)
	})
}

////////////////////////////////////////////////////////////////////////////////
// PRIVATE METHODS

func (i *Interrupt) set(set bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.ctx != nil {
		i.ctx.Set(set)
	}
}
