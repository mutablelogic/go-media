package test

import (
	"context"
	"os"
	"sync"
	"testing"

	// Packages
	manager "github.com/mutablelogic/go-media/profile/manager"
)

///////////////////////////////////////////////////////////////////////////////
// GLOBALS

var (
	shared  *manager.Profile
	cancels cancelRegistry
)

///////////////////////////////////////////////////////////////////////////////
// TYPES

type cancelRegistry struct {
	mu      sync.Mutex
	cancels map[*testing.T]context.CancelFunc
}

func (r *cancelRegistry) Store(t *testing.T, cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels == nil {
		r.cancels = make(map[*testing.T]context.CancelFunc)
	}
	r.cancels[t] = cancel
}

func (r *cancelRegistry) LoadAndDelete(t *testing.T) (context.CancelFunc, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels == nil {
		return nil, false
	}
	cancel, ok := r.cancels[t]
	if ok {
		delete(r.cancels, t)
	}
	return cancel, ok
}

///////////////////////////////////////////////////////////////////////////////
// LIFECYCLE

// Main is the test main function for tests. It creates a manager, which each
// test gets from Begin, and runs the tests.
func Main(m *testing.M, setup func(*manager.Profile) (func(), error), opts ...manager.Opt) {
	os.Exit(run(m, setup, opts...))
}

func run(m *testing.M, setup func(*manager.Profile) (func(), error), opts ...manager.Opt) int {
	profile, err := manager.New(context.Background(), opts...)
	if err != nil {
		panic(err)
	}
	if setup != nil {
		if teardown, err := setup(profile); err != nil {
			panic(err)
		} else if teardown != nil {
			defer teardown()
		}
	}
	shared = profile
	defer func() { shared = nil }()
	return m.Run()
}

// Begin returns the shared test manager and a per-test context.
func Begin(t *testing.T) (*manager.Profile, context.Context) {
	t.Helper()
	if shared == nil {
		t.Fatal("test manager is not initialized; call test.Main from TestMain")
	}
	base := context.Background()
	baseCancel := func() {}
	if deadline, ok := t.Deadline(); ok {
		base, baseCancel = context.WithDeadline(base, deadline)
	}
	ctx, cancel := context.WithCancel(base)
	stop := func() {
		cancel()
		baseCancel()
	}
	cancels.Store(t, context.CancelFunc(stop))
	t.Cleanup(func() {
		if cancel, ok := cancels.LoadAndDelete(t); ok {
			cancel()
		}
	})
	return shared, ctx
}

// End releases the per-test context created by Begin.
func End(t *testing.T) {
	t.Helper()
	if cancel, ok := cancels.LoadAndDelete(t); ok {
		cancel()
	}
}
