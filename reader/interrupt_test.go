package reader_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	// Packages
	reader "github.com/mutablelogic/go-media/reader"
	assert "github.com/stretchr/testify/assert"
	require "github.com/stretchr/testify/require"
)

// silent returns the address of a server which accepts connections, and sends
// nothing
func silent(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { conn.Close() })
		}
	}()
	return listener.Addr().String()
}

func count(t *testing.T, r *reader.Reader, ctx context.Context) (int, error) {
	t.Helper()
	n := 0
	err := r.Decode(ctx, func(*reader.Packet) error { n++; return nil }, nil)
	return n, err
}

func Test_OpenContext(t *testing.T) {
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	assert.NoError(t, r.Close())

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = reader.Open(ctx, filepath.Join("..", "etc", "test", "sample.mp4"))
	assert.Equal(t, context.Canceled, err)
}

func Test_OpenContext_silent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := reader.Open(ctx, "http://"+silent(t)+"/a.wav")
	assert.Equal(t, context.DeadlineExceeded, err)
	assert.Less(t, time.Since(start), 5*time.Second)
}

// A read which is waiting is stopped, and goes on from there the next time
func Test_Decode_stalled(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "etc", "test", "jfk.wav"))
	require.NoError(t, err)
	resume := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		select {
		case <-resume:
			w.Write(data[len(data)/2:])
		case <-r.Context().Done():
		}
	}))
	defer server.Close()

	want, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "jfk.wav"))
	require.NoError(t, err)
	defer want.Close()
	all, err := count(t, want, t.Context())
	require.NoError(t, err)

	r, err := reader.Open(t.Context(), server.URL + "/jfk.wav")
	require.NoError(t, err)
	defer r.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	first, err := count(t, r, ctx)
	assert.Equal(t, context.DeadlineExceeded, err)
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Positive(t, first)

	close(resume)
	rest, err := count(t, r, t.Context())
	assert.NoError(t, err)
	assert.InDelta(t, all, first+rest, 1)
}

// A file has every packet, though cancelled between them
func Test_Decode_resume(t *testing.T) {
	r, err := reader.Open(t.Context(), filepath.Join("..", "etc", "test", "sample.mp4"))
	require.NoError(t, err)
	defer r.Close()
	all, err := count(t, r, t.Context())
	require.NoError(t, err)
	require.NoError(t, r.Seek(0, 0))

	first := 0
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	assert.Equal(t, context.Canceled, r.Decode(ctx, func(*reader.Packet) error {
		if first++; first == all/2 {
			cancel()
		}
		return nil
	}, nil))
	rest, err := count(t, r, t.Context())
	assert.NoError(t, err)
	assert.Equal(t, all, first+rest)
}
