package graph_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	reader "github.com/mutablelogic/go-media/reader"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// openDevice adds a source for the device which an environment variable has,
// as "<format> <address> [<option>=<value>...]", or skips the test
func openDevice(t *testing.T, g *graph.Graph, name, env string) {
	t.Helper()
	args := strings.Fields(os.Getenv(env))
	if len(args) < 2 {
		t.Skip(env, " isn't set")
	}
	r, err := reader.Open(t.Context(), args[1], reader.WithInput(args[0], args[2:]...))
	require.NoError(t, err)
	require.True(t, r.IsDevice())
	_, err = g.AddSource(name, r, graph.WithSharedClock())
	require.NoError(t, err)
}

// A camera and a microphone are recorded until the graph is cancelled. The
// microphone is the camera's when it isn't set. On a Mac:
//
//	TEST_CAMERA="avfoundation 0:none framerate=30" TEST_MICROPHONE="avfoundation none:0"
//	TEST_CAMERA="avfoundation 0:0 framerate=30"
func Test_Run_devices(t *testing.T) {
	const length = 3.0
	g := graph.New()
	defer g.Close()
	openDevice(t, g, "cam", "TEST_CAMERA")
	mic := "cam"
	if os.Getenv("TEST_MICROPHONE") != "" {
		mic = "mic"
		openDevice(t, g, mic, "TEST_MICROPHONE")
	}
	path := addPath(t, g, "mp4")

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	live := new(track)
	_, err := g.AddFrameTarget("count", func(f frame.Frame) error {
		if live.add(f); live.last() >= length {
			cancel()
		}
		return nil
	})
	require.NoError(t, err)
	require.NoError(t, g.Parse("[cam:v]scale=320:-2[file:0];[cam:v]scale=16:16[count:0];["+mic+":a]aresample=48000[file:1]"))
	start := time.Now()
	require.ErrorIs(t, g.Run(ctx), context.Canceled)
	t.Logf("ran for %v, with %d pictures", time.Since(start), len(live.at))

	got := decode(t, path)
	require.Len(t, got, 2)
	for index, tr := range got {
		gap := 0.0
		for i := 1; i < len(tr.at); i++ {
			gap = max(gap, tr.at[i]-tr.at[i-1])
		}
		t.Logf("stream %d: %d frames, from %.3fs to %.3fs, longest gap %.3fs", index, len(tr.at), tr.at[0], tr.last(), gap)
		assert.InDelta(t, length, tr.last(), 0.5)
		assert.Less(t, tr.at[0], 0.5)
		assert.Less(t, gap, 0.3)
	}
}
