package graph_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	// Packages
	frame "github.com/mutablelogic/go-media/frame"
	graph "github.com/mutablelogic/go-media/graph"
	pausetest "github.com/mutablelogic/go-media/internal/pausetest"
	profile "github.com/mutablelogic/go-media/profile"
	reader "github.com/mutablelogic/go-media/reader"
	writer "github.com/mutablelogic/go-media/writer"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// silentTarget returns a graph whose target is a server which accepts
// connections, and doesn't answer, and a channel which has each connection
func silentTarget(t *testing.T) (*graph.Graph, <-chan net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	conns := make(chan net.Conn, 1)
	go func() {
		if conn, err := listener.Accept(); err == nil {
			t.Cleanup(func() { conn.Close() })
			conns <- conn
		}
	}()

	g := graph.New()
	t.Cleanup(func() { g.Close() })
	w, err := writer.Create(t.Context(), "rtmp://"+listener.Addr().String()+"/live/key", profile.OutputWithName("flv"))
	require.NoError(t, err)
	_, err = g.AddTarget("live", w, graph.WithProfile(audioProfile(t, "aac", nil)))
	require.NoError(t, err)
	require.NoError(t, g.Parse("sine[live:0]"))
	return g, conns
}

// It's cancelled while a writer waits for its server
func Test_Run_cancel_opening(t *testing.T) {
	g, conns := silentTarget(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-conns
		cancel()
	}()
	start := time.Now()
	assert.Equal(t, context.Canceled, g.Run(ctx))
	assert.Less(t, time.Since(start), 5*time.Second)
}

func Test_Close_opening(t *testing.T) {
	g, conns := silentTarget(t)
	result := make(chan error, 1)
	go func() { result <- g.Run(t.Context()) }()
	<-conns
	assert.NoError(t, g.Close())
	assert.Equal(t, context.Canceled, <-result)
}

// Its output is complete when it's cancelled while a source sends nothing
func Test_Run_cancel_stalled(t *testing.T) {
	data, err := os.ReadFile(samplePath("jfk.wav"))
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()

	g := graph.New()
	defer g.Close()
	addSource(t, g, "speech", server.URL+"/jfk.wav")
	path := addPath(t, g, "mp4")
	require.NoError(t, g.Parse("[speech:a]volume=0.5[file:1]"))
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	start := time.Now()
	assert.Equal(t, context.DeadlineExceeded, g.Run(ctx))
	assert.Less(t, time.Since(start), 5*time.Second)
	require.NoError(t, g.Close())
	got := decode(t, path)
	require.NotEmpty(t, got)
	for _, track := range got {
		assert.InDelta(t, 5.5, track.last(), 0.5)
	}
}

// panics is an output which panics
type panics struct{}

func (panics) Write([]byte) (int, error) {
	panic("the output panics")
}

// It can be closed after a writer panics while it's opened
func Test_Close_panic(t *testing.T) {
	g := graph.New()
	w, err := writer.NewWriter(panics{}, profile.OutputWithName("wav"))
	require.NoError(t, err)
	_, err = g.AddTarget("out", w)
	require.NoError(t, err)
	require.NoError(t, g.Parse("sine=duration=1[out:0]"))
	assert.Panics(t, func() { _ = g.Run(t.Context()) })
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		defer func() { _ = recover() }() // As the output does so again
		_ = g.Close()
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close doesn't return")
	}
}

// pausedSource returns a graph whose source is a server which has stopped before its
// first picture, and the server
func pausedSource(t *testing.T) (*graph.Graph, *pausetest.Server) {
	t.Helper()
	server := pausetest.New(t, samplePath("sample.mp4"))
	r, err := reader.Open(t.Context(), server.URL, reader.WithInput("", "short_seek_size=1000"))
	require.NoError(t, err)
	video, _ := r.BestStream(profile.Video)
	// Read past what it has kept
	n := 0
	require.NoError(t, r.Decode(t.Context(), func(*reader.Packet) error {
		if n++; n == 300 {
			return io.EOF
		}
		return nil
	}, nil))
	server.Pause()
	require.NoError(t, r.Seek(t.Context(), video, 0))
	g := graph.New()
	t.Cleanup(func() { g.Close() })
	_, err = g.AddSource("in", r)
	require.NoError(t, err)
	_, err = g.AddFrameTarget("out", func(frame.Frame) error { return io.EOF })
	require.NoError(t, err)
	require.NoError(t, g.Parse(fmt.Sprintf("[in:%d]null[out:0]", video)))
	return g, server
}

// It's cancelled while a source waits for its first picture, and can run again
func Test_Run_cancel_picture(t *testing.T) {
	g, server := pausedSource(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		<-server.Waiting()
		cancel()
	}()
	start := time.Now()
	assert.Equal(t, context.Canceled, g.Run(ctx))
	assert.Less(t, time.Since(start), 3*time.Second)
	assert.NoError(t, g.Run(t.Context()))
}

func Test_Close_picture(t *testing.T) {
	g, server := pausedSource(t)
	result := make(chan error, 1)
	go func() { result <- g.Run(t.Context()) }()
	<-server.Waiting()
	start := time.Now()
	assert.NoError(t, g.Close())
	assert.Less(t, time.Since(start), 3*time.Second)
	assert.Equal(t, context.Canceled, <-result)
}
